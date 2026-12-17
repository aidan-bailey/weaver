package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// serveSymbols answers the weaver repository's symbols route from byPath, the
// response (a symbolsAnswer) of each file. A path not in it is a 404
// path_not_found, as the API answers a path that is not in the mirror.
func serveSymbols(api *fakeAPI, repoID string, byPath map[string]any) {
	api.on(codeRoute(repoID, "symbols"), func(w http.ResponseWriter, r *http.Request) {
		answer, ok := byPath[r.URL.Query().Get("path")]
		if !ok {
			writeKeyedError(w, http.StatusNotFound, "path_not_found", "path not found in this ref")
			return
		}
		writeAPIData(w, answer, nil)
	})
}

// symbolsAnswer is repoCodeSymbolsResponse (api/internal/handler/repo_code.go).
func symbolsAnswer(path string, symbols ...map[string]any) map[string]any {
	if symbols == nil {
		symbols = []map[string]any{}
	}
	return map[string]any{
		"ref": "main", "commit": codeCommit, "synced_at": codeSynced,
		"path": path, "symbols": symbols, "truncated": false,
	}
}

// symbolJSON is repoCodeSymbolJSON; children are its members.
func symbolJSON(kind, name, namePath string, start, end int, children ...map[string]any) map[string]any {
	s := map[string]any{"name": name, "name_path": namePath, "kind": kind, "start_line": start, "end_line": end}
	if len(children) > 0 {
		s["children"] = children
	}
	return s
}

// symbolPathsAsked is the decoded path of each symbols request, in order.
func symbolPathsAsked(t *testing.T, api *fakeAPI, repoID string) []string {
	t.Helper()
	var out []string
	for _, c := range api.sent(codeRoute(repoID, "symbols")) {
		q, err := url.ParseQuery(c.Query)
		if err != nil {
			t.Fatalf("query %q: %v", c.Query, err)
		}
		out = append(out, q.Get("path"))
	}
	return out
}

func TestGetSymbols_OutlinesEachFileInOrder(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveSymbols(api, codeRepoWeaverID, map[string]any{
		"mcp/budget.go": symbolsAnswer("mcp/budget.go",
			symbolJSON("Function", "cutToLines", "cutToLines", 24, 41),
			symbolJSON("Struct", "output", "output", 44, 47, symbolJSON("Method", "room", "output/room", 50, 52)),
			symbolJSON("Function", "shortCommit", "shortCommit", 173, 173)),
		"a b.go": symbolsAnswer("a b.go"),
	})
	text, isErr := runTool(t, handleGetSymbols, map[string]any{
		"repository": "weaver", "paths": []string{"/mcp/budget.go", " a b.go ", "mcp/budget.go"},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	synced := " · main (0123456) · Mirror last synced: " + codeSynced + "\n"
	want := "# acme/weaver\n\n" +
		"## mcp/budget.go" + synced +
		"Function cutToLines 24-41\nStruct output 44-47\n  Method output/room 50-52\nFunction shortCommit 173\n\n" +
		"## a b.go" + synced + "No symbols.\n\n"
	if text != want {
		t.Errorf("result:\n%s\nwant:\n%s", text, want)
	}
	reqs := api.requests()
	if len(reqs) != 3 || !strings.HasPrefix(reqs[0], "GET /api/v1/repositories?") {
		t.Errorf("want the repository list and two symbols requests, got %v", reqs)
	}
	if got := symbolPathsAsked(t, api, codeRepoWeaverID); strings.Join(got, "|") != "mcp/budget.go|a b.go" {
		t.Errorf("asked for %q, want mcp/budget.go then a b.go, the repeated path once", got)
	}
}

func TestGetSymbols_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveSymbols(api, codeRepoWeaverID, map[string]any{
		"mcp/budget.go": symbolsAnswer("mcp/budget.go", symbolJSON("Function", "cutToLines", "cutToLines", 24, 41)),
	})
	text, isErr := runTool(t, handleGetSymbols, map[string]any{
		"repository": "weaver", "paths": []string{"nope.go", "mcp/budget.go"},
	})
	if isErr {
		t.Fatalf("a failed file with a good one is not an error result: %s", text)
	}
	for _, want := range []string{"## nope.go\n\nFAILED: ", "error_key path_not_found", "## mcp/budget.go", "Function cutToLines 24-41"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if n := len(api.sent(codeRoute(codeRepoWeaverID, "symbols"))); n != 2 {
		t.Errorf("made %d symbols requests, want 2", n)
	}
}

func TestGetSymbols_ARepositoryRefusalStopsIt(t *testing.T) {
	t.Run("warming stops at once and says to use search_code", func(t *testing.T) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		api.on(codeRoute(codeRepoWeaverID, "symbols"), func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_warming", "code intelligence is warming up")
		})
		text, isErr := runTool(t, handleGetSymbols, map[string]any{
			"repository": "weaver", "paths": []string{"a.go", "b.go", "c.go"},
		})
		if !isErr {
			t.Errorf("no file answered, so the result is an error: %s", text)
		}
		if n := len(api.sent(codeRoute(codeRepoWeaverID, "symbols"))); n != 1 {
			t.Errorf("made %d symbols requests, want 1: the rest are not sent", n)
		}
		for _, want := range []string{
			"Code intelligence stopped answering for this repository: ", "error_key code_intelligence_warming",
			"Not answered: a.go, b.go, c.go. Use search_code now, or retry in a minute.",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("result lacks %q:\n%s", want, text)
			}
		}
	})
	t.Run("off after a good file keeps the file and says nothing of a retry", func(t *testing.T) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		api.on(codeRoute(codeRepoWeaverID, "symbols"), func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("path") == "a.go" {
				writeAPIData(w, symbolsAnswer("a.go", symbolJSON("Function", "A", "A", 1, 3)), nil)
				return
			}
			writeKeyedError(w, http.StatusConflict, "code_intelligence_off", "code intelligence is off for this repository")
		})
		text, isErr := runTool(t, handleGetSymbols, map[string]any{
			"repository": "weaver", "paths": []string{"a.go", "b.go", "c.go"},
		})
		if isErr {
			t.Errorf("a file answered, so the result is not an error: %s", text)
		}
		if n := len(api.sent(codeRoute(codeRepoWeaverID, "symbols"))); n != 2 {
			t.Errorf("made %d symbols requests, want 2", n)
		}
		for _, want := range []string{"## a.go", "Function A 1-3", "Code intelligence stopped answering for this repository: ", "error_key code_intelligence_off", "Not answered: b.go, c.go."} {
			if !strings.Contains(text, want) {
				t.Errorf("result lacks %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "retry in a minute") {
			t.Errorf("an off switch is not retried:\n%s", text)
		}
	})
}

func TestGetSymbols_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	twentyOne := make([]string, 21)
	for i := range twentyOne {
		twentyOne[i] = fmt.Sprintf("f%d.go", i)
	}
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"no repository", map[string]any{"paths": []string{"a.go"}}, "repository is required"},
		{"no paths", map[string]any{"repository": "weaver"}, "paths"},
		{"a blank path", map[string]any{"repository": "weaver", "paths": []string{"a.go", "  "}}, "blank"},
		{"a path of slashes", map[string]any{"repository": "weaver", "paths": []string{"/"}}, "blank"},
		{"21 paths", map[string]any{"repository": "weaver", "paths": twentyOne}, "at most 20"},
		{"paths as a string", map[string]any{"repository": "weaver", "paths": "a.go"}, "invalid arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			text, isErr := runTool(t, handleGetSymbols, tc.args)
			if !isErr {
				t.Errorf("want an error result, got: %s", text)
			}
			if !strings.Contains(text, tc.want) {
				t.Errorf("error lacks %q: %s", tc.want, text)
			}
			if reqs := api.requests(); len(reqs) != 0 {
				t.Errorf("made requests before refusing: %v", reqs)
			}
		})
	}
}

func TestGetSymbols_ManyFilesStayUnderTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	byPath := map[string]any{}
	var paths []string
	for f := 0; f < 20; f++ {
		path := fmt.Sprintf("pkg/file%02d.go", f)
		paths = append(paths, path)
		symbols := make([]map[string]any, 400)
		for i := range symbols {
			name := fmt.Sprintf("SymbolWithAVeryLongDescriptiveNameNumber%03dInFile%02d", i, f)
			symbols[i] = symbolJSON("Function", name, name, i*10+1, i*10+9)
		}
		byPath[path] = symbolsAnswer(path, symbols...)
	}
	serveSymbols(api, codeRepoWeaverID, byPath)
	text, isErr := runTool(t, handleGetSymbols, map[string]any{"repository": "weaver", "paths": paths})
	if isErr {
		t.Fatalf("error result: %.300s", text)
	}
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	for _, want := range []string{
		"symbols shown", "find_symbols", "pkg/file19.go",
		`the call that reads the rest: get_symbols {"repository":"weaver","paths":[`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q (tail: %s)", want, text[max(0, len(text)-1500):])
		}
	}
	if strings.Contains(text, "## pkg/file19.go") {
		t.Errorf("a file that was not reached is printed")
	}
	if strings.Contains(text, "paths not reached: ") {
		t.Errorf("the paths are named only when the call is too long to print:\n%s", text[max(0, len(text)-1500):])
	}
}

func TestGetSymbols_TheCallToTheRestSurvivesLongPaths(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	byPath := map[string]any{}
	var paths []string
	for f := 0; f < 20; f++ {
		path := fmt.Sprintf("internal/some/deeply/nested/package/dir%02d/file%02d.go", f, f)
		paths = append(paths, path)
		symbols := make([]map[string]any, 400)
		for i := range symbols {
			name := fmt.Sprintf("SymbolWithAVeryLongDescriptiveNameNumber%03dInFile%02d", i, f)
			symbols[i] = symbolJSON("Function", name, name, i*10+1, i*10+9)
		}
		byPath[path] = symbolsAnswer(path, symbols...)
	}
	serveSymbols(api, codeRepoWeaverID, byPath)
	text, isErr := runTool(t, handleGetSymbols, map[string]any{"repository": "weaver", "paths": paths})
	if isErr {
		t.Fatalf("error result: %.300s", text)
	}
	trailer := text[strings.LastIndex(text, "\n---\n"):]
	if strings.Contains(trailer, "(more was left out)") {
		t.Errorf("the trailer overflowed:\n%s", trailer)
	}
	want := "the call that reads the rest: get_symbols {"
	if !strings.Contains(trailer, want) || !strings.Contains(trailer, `"internal/some/deeply/nested/package/dir19/file19.go"]}`) {
		t.Errorf("the trailer lacks the call, ending with the last path:\n%s", trailer)
	}
	if strings.Contains(trailer, "paths not reached: ") {
		t.Errorf("a call that is printed needs no list of paths:\n%s", trailer)
	}
}

func TestGetSymbols_ATruncatedAnswerSaysSo(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	answer := symbolsAnswer("big.go", symbolJSON("Function", "A", "A", 1, 3))
	answer["truncated"] = true
	serveSymbols(api, codeRepoWeaverID, map[string]any{"big.go": answer})
	text, isErr := runTool(t, handleGetSymbols, map[string]any{"repository": "weaver", "paths": []string{"big.go"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "the first 1,000") {
		t.Errorf("a cut answer must say it holds the first 1,000 symbols:\n%s", text)
	}
}

// serveFindSymbols answers the symbols/find route of a repository from
// byName, the response (a findAnswer) for each name asked, keyed on the
// request's name. A name not in it answers an empty symbols list.
func serveFindSymbols(api *fakeAPI, repoID string, byName map[string]any) {
	api.on(codeRoute(repoID, "symbols/find"), func(w http.ResponseWriter, r *http.Request) {
		answer, ok := byName[r.URL.Query().Get("name")]
		if !ok {
			answer = findAnswer()
		}
		writeAPIData(w, answer, nil)
	})
}

// findAnswer is repoCodeFindResponse (api/internal/handler/repo_code.go).
func findAnswer(symbols ...map[string]any) map[string]any {
	if symbols == nil {
		symbols = []map[string]any{}
	}
	return map[string]any{
		"ref": "main", "commit": codeCommit, "synced_at": codeSynced,
		"symbols": symbols, "truncated": false,
	}
}

// foundSymbol is a find result, repoCodeSymbolJSON with its path.
func foundSymbol(kind, namePath, path string, start, end int, body *string) map[string]any {
	s := symbolJSON(kind, namePath[strings.LastIndex(namePath, "/")+1:], namePath, start, end)
	s["path"] = path
	if body != nil {
		s["body"] = *body
	}
	return s
}

func strPtr(s string) *string { return &s }

// findNamesAsked is the decoded name of each find request to a repository,
// in order.
func findNamesAsked(t *testing.T, api *fakeAPI, repoID string) []string {
	t.Helper()
	var out []string
	for _, c := range api.sent(codeRoute(repoID, "symbols/find")) {
		q, err := url.ParseQuery(c.Query)
		if err != nil {
			t.Fatalf("query %q: %v", c.Query, err)
		}
		out = append(out, q.Get("name"))
	}
	return out
}

func TestFindSymbols_TwoNamesOverTwoRepositories(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveFindSymbols(api, codeRepoWeaverID, map[string]any{
		"Total": findAnswer(foundSymbol("Function", "Total", "pkg/shapes/shapes.go", 32, 38, nil)),
	})
	serveFindSymbols(api, codeRepoLoomID, map[string]any{
		"Circle/Area": findAnswer(foundSymbol("Method", "Circle/Area", "shapes.go", 9, 11, nil)),
	})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{
		"names": []string{"Total", "Circle/Area"}, "repositories": []string{"weaver", "loom"},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, id := range []string{codeRepoWeaverID, codeRepoLoomID} {
		if got := findNamesAsked(t, api, id); strings.Join(got, "|") != "Total|Circle/Area" {
			t.Errorf("repository %s was asked %q, want Total then Circle/Area", id, got)
		}
	}
	for _, c := range api.sent("GET /api/v1/repositories/c0de") {
		if strings.Contains(c.Query, "body") || strings.Contains(c.Query, "substring") || strings.Contains(c.Query, "path=") {
			t.Errorf("an unset parameter was sent: %s", c.Query)
		}
	}
	for _, want := range []string{
		"## acme/weaver · main (0123456) · Mirror last synced: " + codeSynced + "\n",
		"- \"Total\": 1 symbol\n",
		"- \"Circle/Area\": no symbols\n",
		"### \"Total\"\nFunction Total · pkg/shapes/shapes.go:32-38\n",
		"## acme/loom · main (0123456)",
		"- \"Total\": no symbols\n",
		"### \"Circle/Area\"\nMethod Circle/Area · shapes.go:9-11\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestFindSymbols_BodyPathAndSubstringAreSent(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveFindSymbols(api, codeRepoWeaverID, map[string]any{
		"Total": findAnswer(foundSymbol("Function", "Total", "pkg/shapes.go", 32, 34, strPtr("func Total() {\n\treturn 1\n}"))),
	})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{
		"names": []string{"Total"}, "repositories": []string{"weaver"}, "body": true, "substring": true, "path": "pkg/",
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	sent := api.sent(codeRoute(codeRepoWeaverID, "symbols/find"))
	if len(sent) != 1 {
		t.Fatalf("made %d find requests, want 1", len(sent))
	}
	q, _ := url.ParseQuery(sent[0].Query)
	if q.Get("body") != "true" || q.Get("substring") != "true" || q.Get("path") != "pkg" || q.Get("name") != "Total" {
		t.Errorf("query %q lacks body=true, substring=true, path=pkg, name=Total", sent[0].Query)
	}
	want := "Function Total · pkg/shapes.go:32-34\n    32\tfunc Total() {\n    33\t\treturn 1\n    34\t}\n"
	if !strings.Contains(text, want) {
		t.Errorf("result lacks %q:\n%s", want, text)
	}
}

func TestFindSymbols_ProjectAsksOnlySwitchedOnRepositories(t *testing.T) {
	serveProject := func(api *fakeAPI, weaverOn, loomOn bool) {
		api.projects("acme/TF")
		api.data("GET /api/v1/acme/projects/TF/repositories", []map[string]any{
			{"id": codeRepoWeaverID, "name": "weaver", "full_name": "acme/weaver", "code_intelligence": weaverOn},
			{"id": codeRepoLoomID, "name": "loom", "full_name": "acme/loom", "code_intelligence": loomOn},
		})
	}
	t.Run("one on", func(t *testing.T) {
		api := newFakeAPI(t)
		serveProject(api, true, false)
		serveFindSymbols(api, codeRepoWeaverID, map[string]any{
			"Total": findAnswer(foundSymbol("Function", "Total", "a.go", 1, 2, nil)),
		})
		text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"Total"}, "project": "acme/TF"})
		if isErr {
			t.Fatalf("error result: %s", text)
		}
		if n := len(api.sent(codeRoute(codeRepoWeaverID, "symbols/find"))); n != 1 {
			t.Errorf("made %d find requests to weaver, want 1", n)
		}
		if n := len(api.sent(codeRoute(codeRepoLoomID, "symbols/find"))); n != 0 {
			t.Errorf("made %d find requests to loom, whose switch is off", n)
		}
		off := "Code intelligence is off for: acme/loom.\n\n## acme/weaver"
		if !strings.Contains(text, off) {
			t.Errorf("result lacks %q:\n%s", off, text)
		}
	})
	t.Run("none on", func(t *testing.T) {
		api := newFakeAPI(t)
		serveProject(api, false, false)
		text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"Total"}, "project": "acme/TF"})
		if !isErr {
			t.Errorf("want an error result: %s", text)
		}
		if !strings.Contains(text, "has no repository with code intelligence on; use search_code") {
			t.Errorf("error lacks the advice: %s", text)
		}
		if n := len(api.sent("GET /api/v1/repositories/")); n != 0 {
			t.Errorf("made %d symbol requests", n)
		}
	})
	t.Run("too many pairs once the repositories are known", func(t *testing.T) {
		api := newFakeAPI(t)
		serveProject(api, true, true)
		names := make([]string, 11)
		for i := range names {
			names[i] = fmt.Sprintf("N%d", i)
		}
		text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": names, "project": "acme/TF"})
		if !isErr || !strings.Contains(text, "at most 20") {
			t.Errorf("want the pair limit as an error, got (%v): %s", isErr, text)
		}
		if n := len(api.sent("GET /api/v1/repositories/")); n != 0 {
			t.Errorf("made %d symbol requests before refusing", n)
		}
	})
}

func TestFindSymbols_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	api.on(codeRoute(codeRepoWeaverID, "symbols/find"), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") == "Area" {
			writeKeyedError(w, http.StatusConflict, "symbol_ambiguous", "More than one symbol matches that name: Area[0], Area[1].")
			return
		}
		writeAPIData(w, findAnswer(foundSymbol("Function", "Total", "a.go", 1, 2, nil)), nil)
	})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"Area", "Total"}, "repositories": []string{"weaver"}})
	if isErr {
		t.Fatalf("a failed name with a good one is not an error result: %s", text)
	}
	for _, want := range []string{
		"- \"Area\": FAILED: More than one symbol matches that name: Area[0], Area[1]. (HTTP 409, error_key symbol_ambiguous",
		"### \"Total\"\nFunction Total · a.go:1-2\n",
		"## acme/weaver · main (0123456)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if n := len(api.sent(codeRoute(codeRepoWeaverID, "symbols/find"))); n != 2 {
		t.Errorf("made %d find requests, want 2", n)
	}
}

func TestFindSymbols_EveryNameFailingIsAnError(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	api.on(codeRoute(codeRepoWeaverID, "symbols/find"), func(w http.ResponseWriter, _ *http.Request) {
		writeKeyedError(w, http.StatusNotFound, "symbol_not_found", "no such symbol")
	})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"A"}, "repositories": []string{"weaver"}})
	if !isErr || !strings.Contains(text, "## acme/weaver\n- \"A\": FAILED: ") {
		t.Errorf("want an error result with the failure and a bare heading, got (%v): %s", isErr, text)
	}
}

func TestFindSymbols_ARepositoryRefusalStopsOnlyThatRepository(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	api.on(codeRoute(codeRepoWeaverID, "symbols/find"), func(w http.ResponseWriter, _ *http.Request) {
		writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_warming", "code intelligence is warming up")
	})
	serveFindSymbols(api, codeRepoLoomID, map[string]any{
		"A": findAnswer(foundSymbol("Function", "A", "a.go", 1, 3, nil)),
		"B": findAnswer(foundSymbol("Function", "B", "b.go", 4, 6, nil)),
	})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"A", "B"}, "repositories": []string{"weaver", "loom"}})
	if isErr {
		t.Fatalf("loom answered, so the result is not an error: %s", text)
	}
	if n := len(api.sent(codeRoute(codeRepoWeaverID, "symbols/find"))); n != 1 {
		t.Errorf("made %d requests to weaver, want 1", n)
	}
	if n := len(api.sent(codeRoute(codeRepoLoomID, "symbols/find"))); n != 2 {
		t.Errorf("made %d requests to loom, want 2", n)
	}
	for _, want := range []string{
		"## acme/weaver\n\nCode intelligence stopped answering for this repository: ", "error_key code_intelligence_warming",
		"Not answered: A, B. Use search_code now, or retry in a minute.",
		"## acme/loom · main (0123456)", "Function A · a.go:1-3", "Function B · b.go:4-6",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestFindSymbols_AnUnresolvedRepositoryIsNamedAndTheRestRun(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveFindSymbols(api, codeRepoWeaverID, map[string]any{"A": findAnswer(foundSymbol("Function", "A", "a.go", 1, 3, nil))})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"A", "A"}, "repositories": []string{"nope", "weaver", "acme/weaver"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.HasPrefix(text, "FAILED nope: ") {
		t.Errorf("the unresolved name must come first:\n%s", text)
	}
	if got := findNamesAsked(t, api, codeRepoWeaverID); len(got) != 1 {
		t.Errorf("weaver was asked %q: a repeated repository and a repeated name are asked once", got)
	}
}

func TestFindSymbols_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	names := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("N%d", i)
		}
		return out
	}
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"no names", map[string]any{"repositories": []string{"weaver"}}, "names"},
		{"a blank name", map[string]any{"names": []string{"A", " "}, "repositories": []string{"weaver"}}, "blank"},
		{"repositories and project", map[string]any{"names": []string{"A"}, "repositories": []string{"weaver"}, "project": "TF"}, "not both"},
		{"neither", map[string]any{"names": []string{"A"}}, "give repositories"},
		{"7 names over 3 repositories", map[string]any{"names": names(7), "repositories": []string{"weaver", "loom", "other"}}, "at most 20"},
		{"names as a string", map[string]any{"names": "A", "repositories": []string{"weaver"}}, "invalid arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			text, isErr := runTool(t, handleFindSymbols, tc.args)
			if !isErr {
				t.Errorf("want an error result, got: %s", text)
			}
			if !strings.Contains(text, tc.want) {
				t.Errorf("error lacks %q: %s", tc.want, text)
			}
			if reqs := api.requests(); len(reqs) != 0 {
				t.Errorf("made requests before refusing: %v", reqs)
			}
		})
	}
}

func TestFindSymbols_BodiesAreDroppedBeforeSymbols(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	byName := map[string]any{}
	for _, n := range []string{"One", "Two", "Three"} {
		var symbols []map[string]any
		for i := 0; i < 10; i++ {
			body := strings.Repeat("x", 3000)
			symbols = append(symbols, foundSymbol("Function", fmt.Sprintf("%s%d", n, i), "pkg/f.go", i*10+1, i*10+9, &body))
		}
		byName[n] = findAnswer(symbols...)
	}
	serveFindSymbols(api, codeRepoWeaverID, byName)
	text, isErr := runTool(t, handleFindSymbols, map[string]any{
		"names": []string{"One", "Two", "Three"}, "repositories": []string{"weaver"}, "body": true,
	})
	if isErr {
		t.Fatalf("error result: %.300s", text)
	}
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	// 30 bodies of 3,000 bytes do not fit; 30 symbol lines do.
	for _, n := range []string{"One", "Two", "Three"} {
		for i := 0; i < 10; i++ {
			want := fmt.Sprintf("Function %s%d · pkg/f.go:%d-%d", n, i, i*10+1, i*10+9)
			if !strings.Contains(text, want) {
				t.Errorf("result lacks the symbol line %q", want)
			}
		}
	}
	for _, want := range []string{"the bodies of ", "read_code", "to see more: narrow with path"} {
		if !strings.Contains(text, want) {
			t.Errorf("trailer lacks %q (tail: %s)", want, text[max(0, len(text)-600):])
		}
	}
}

func TestFindSymbols_ABodyLargerThanTheRoom(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveFindSymbols(api, codeRepoWeaverID, map[string]any{
		"Big": findAnswer(foundSymbol("Function", "Big", "big.go", 1, 900, strPtr(strings.Repeat("y", 60000)))),
	})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"Big"}, "repositories": []string{"weaver"}, "body": true})
	if isErr {
		t.Fatalf("error result: %.300s", text)
	}
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if !strings.Contains(text, "Function Big · big.go:1-900") {
		t.Errorf("the symbol line is missing:\n%.500s", text)
	}
	if strings.Contains(text, "yyyy") {
		t.Errorf("the body that does not fit was printed")
	}
	if !strings.Contains(text, "the body of 1 symbol, to fit: read the ranges shown with read_code") {
		t.Errorf("the trailer must send the reader to read_code:\n%s", text[max(0, len(text)-500):])
	}
}

func TestFindSymbols_AWholeNameThatDoesNotFitIsLeftOutAndNamed(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	var symbols []map[string]any
	for i := 0; i < 1000; i++ { // the API cuts a find at 100; the fake need not
		symbols = append(symbols, foundSymbol("Function", fmt.Sprintf("ASymbolWithAVeryLongDescriptiveNameNumber%03d", i), "pkg/some/deep/dir/file.go", i*10+1, i*10+9, nil))
	}
	serveFindSymbols(api, codeRepoWeaverID, map[string]any{
		"Many": findAnswer(symbols...),
		"Few":  findAnswer(foundSymbol("Function", "Few", "f.go", 1, 2, nil)),
	})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{
		"names": []string{"Many", "Few"}, "repositories": []string{"weaver"}, "path": "/pkg/some/", "substring": true,
	})
	if isErr {
		t.Fatalf("error result: %.300s", text)
	}
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	// The call that returns the rest comes first, then the advice, then the notes.
	trailer := text[strings.LastIndex(text, "\n---\n"):]
	last := -1
	for _, want := range []string{
		`- the call that returns the rest: find_symbols {"names":["Many"],"repositories":["acme/weaver"],"path":"pkg/some","substring":true}` + "\n",
		"- to see more: narrow with path",
		`- acme/weaver: "Many" (1000 symbols) not shown`,
	} {
		at := strings.Index(trailer, want)
		if at < 0 || at < last {
			t.Errorf("trailer lacks %q, or has it out of order:\n%s", want, trailer)
		}
		last = at
	}
	for _, want := range []string{`- "Many": 1000 symbols`, "### \"Few\"", `acme/weaver: "Many" (1000 symbols) not shown`, "to see more: narrow with path"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q (tail: %s)", want, text[max(0, len(text)-500):])
		}
	}
	if strings.Contains(text, "### \"Many\"") {
		t.Errorf("a name that does not fit was printed")
	}
}

func TestFindSymbols_ACommitThatMovesMidCall(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	moved := findAnswer(foundSymbol("Function", "B", "b.go", 1, 2, nil))
	moved["commit"] = "fedcba9876543210fedcba9876543210fedcba98"
	serveFindSymbols(api, codeRepoWeaverID, map[string]any{
		"A": findAnswer(foundSymbol("Function", "A", "a.go", 1, 2, nil)),
		"B": moved,
	})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"A", "B"}, "repositories": []string{"weaver"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"## acme/weaver · main (0123456)", "### \"A\"\n", "### \"B\" · main (fedcba9)\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestFindSymbols_ATruncatedAnswerSaysSo(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	cut := findAnswer(foundSymbol("Function", "A", "a.go", 1, 2, nil))
	cut["truncated"] = true
	serveFindSymbols(api, codeRepoWeaverID, map[string]any{"A": cut})
	text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"A"}, "repositories": []string{"weaver"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	want := "- \"A\": 1 symbol; the API cut the list at 100: narrow with path or give a fuller name path\n"
	if !strings.Contains(text, want) {
		t.Errorf("result lacks %q:\n%s", want, text)
	}
}

func TestFindSymbols_ABodyTheAPILeftOutSaysSo(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	cut := findAnswer(
		foundSymbol("Function", "A", "a.go", 1, 2, strPtr("func A() {}")),
		foundSymbol("Function", "B", "b.go", 5, 9, nil))
	cut["truncated"] = true
	serveFindSymbols(api, codeRepoWeaverID, map[string]any{"A": cut})
	text, _ := runTool(t, handleFindSymbols, map[string]any{"names": []string{"A"}, "repositories": []string{"weaver"}, "body": true})
	if want := "Function B · b.go:5-9 (body left out by the API: read_code this range)\n"; !strings.Contains(text, want) {
		t.Errorf("result lacks %q:\n%s", want, text)
	}
	if strings.Contains(text, "Function A · a.go:1-2 (body left") {
		t.Errorf("a symbol with its body is not marked:\n%s", text)
	}
}

// serveReferences answers the symbols/references route of a repository from
// byName, the response (a referencesAnswer) for each name asked, keyed on the
// request's name. A name not in it answers an empty list.
func serveReferences(api *fakeAPI, repoID string, byName map[string]any) {
	api.on(codeRoute(repoID, "symbols/references"), func(w http.ResponseWriter, r *http.Request) {
		answer, ok := byName[r.URL.Query().Get("name")]
		if !ok {
			answer = referencesAnswer()
		}
		writeAPIData(w, answer, nil)
	})
}

// referencesAnswer is repoCodeReferencesResponse (api/internal/handler/repo_code.go).
func referencesAnswer(refs ...map[string]any) map[string]any {
	if refs == nil {
		refs = []map[string]any{}
	}
	return map[string]any{
		"ref": "main", "commit": codeCommit, "synced_at": codeSynced,
		"references": refs, "truncated": false,
	}
}

// referenceJSON is repoCodeReferenceJSON; enclosing is repoCodeEnclosingJSON,
// omitted for a reference outside any symbol.
func referenceJSON(path string, line int, text string, before, after []string, enclosing map[string]any) map[string]any {
	if before == nil {
		before = []string{}
	}
	if after == nil {
		after = []string{}
	}
	r := map[string]any{"path": path, "line": line, "text": text, "context_before": before, "context_after": after}
	if enclosing != nil {
		r["symbol"] = enclosing
	}
	return r
}

func enclosingJSON(kind, namePath string, start, end int) map[string]any {
	return map[string]any{"name_path": namePath, "kind": kind, "start_line": start, "end_line": end}
}

// referenceQueriesAsked is the decoded name and path of each references
// request to a repository, in order, as "name|path".
func referenceQueriesAsked(t *testing.T, api *fakeAPI, repoID string) []string {
	t.Helper()
	var out []string
	for _, c := range api.sent(codeRoute(repoID, "symbols/references")) {
		q, err := url.ParseQuery(c.Query)
		if err != nil {
			t.Fatalf("query %q: %v", c.Query, err)
		}
		out = append(out, q.Get("name")+"|"+q.Get("path"))
	}
	return out
}

func TestFindReferences_GroupsByFileAndPrintsASharedLineOnce(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	fn := enclosingJSON("Function", "main", 10, 14)
	serveReferences(api, codeRepoWeaverID, map[string]any{
		"Total": referencesAnswer(
			referenceJSON("main.go", 11, "\tfmt.Println(shapes.Total(c))",
				[]string{"\tc := shapes.Circle{Radius: 2}"}, []string{"\tfmt.Println(shapes.Total(c, c))"}, fn),
			referenceJSON("main.go", 12, "\tfmt.Println(shapes.Total(c, c))",
				[]string{"\tfmt.Println(shapes.Total(c))"}, []string{"\tfmt.Println(c.Area())"}, fn),
			referenceJSON("pkg/shapes/shapes_test.go", 3, "\t_ = Total", nil, nil, nil)),
	})
	text, isErr := runTool(t, handleFindReferences, map[string]any{
		"repository": "weaver",
		"symbols":    []map[string]any{{"name": "Total", "path": "pkg/shapes/shapes.go"}},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	want := "# acme/weaver\n\n" +
		"## Total (pkg/shapes/shapes.go) · main (0123456) · Mirror last synced: " + codeSynced + "\n" +
		"3 references in 2 files. Reference lines read N:text and context lines N-text.\n\n" +
		"### main.go\n" +
		"11, 12 in Function main (10-14)\n" +
		"10-\tc := shapes.Circle{Radius: 2}\n" +
		"11:\tfmt.Println(shapes.Total(c))\n" +
		"12:\tfmt.Println(shapes.Total(c, c))\n" +
		"13-\tfmt.Println(c.Area())\n\n" +
		"### pkg/shapes/shapes_test.go\n" +
		"3 at the top level\n" +
		"3:\t_ = Total\n\n"
	if text != want {
		t.Errorf("result:\n%s\nwant:\n%s", text, want)
	}
	if strings.Contains(text, "\n12-") || strings.Count(text, "\n12:") != 1 {
		t.Errorf("line 12 must print once, as a reference:\n%s", text)
	}
	if got := referenceQueriesAsked(t, api, codeRepoWeaverID); strings.Join(got, ",") != "Total|pkg/shapes/shapes.go" {
		t.Errorf("asked %q, want one request for Total in pkg/shapes/shapes.go", got)
	}
}

func TestFindReferences_SeveralSymbolsInOrderOneAtATime(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveReferences(api, codeRepoWeaverID, map[string]any{
		"Total":       referencesAnswer(referenceJSON("a.go", 5, "Total()", nil, nil, nil)),
		"Circle/Area": referencesAnswer(referenceJSON("b.go", 7, "c.Area()", nil, nil, enclosingJSON("Method", "Circle/Perimeter", 6, 9))),
	})
	text, isErr := runTool(t, handleFindReferences, map[string]any{
		"repository": "weaver",
		"symbols": []map[string]any{
			{"name": "Total", "path": "/pkg/shapes/shapes.go"},
			{"name": "Circle/Area", "path": "pkg/shapes/shapes.go"},
			{"name": "Total", "path": "pkg/shapes/shapes.go"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if got := referenceQueriesAsked(t, api, codeRepoWeaverID); strings.Join(got, ",") != "Total|pkg/shapes/shapes.go,Circle/Area|pkg/shapes/shapes.go" {
		t.Errorf("asked %q, want Total then Circle/Area, the repeat once and the slash trimmed", got)
	}
	first := strings.Index(text, "## Total (pkg/shapes/shapes.go)")
	second := strings.Index(text, "## Circle/Area (pkg/shapes/shapes.go)")
	if first < 0 || second < first {
		t.Errorf("want the two symbols in the order given:\n%s", text)
	}
	if !strings.Contains(text, "7 in Method Circle/Perimeter (6-9)") {
		t.Errorf("result lacks the enclosing symbol:\n%s", text)
	}
}

func TestFindReferences_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	api.on(codeRoute(codeRepoWeaverID, "symbols/references"), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") == "Nope" {
			writeKeyedError(w, http.StatusNotFound, "symbol_not_found", "no symbol Nope in a.go")
			return
		}
		writeAPIData(w, referencesAnswer(referenceJSON("b.go", 2, "Real()", nil, nil, nil)), nil)
	})
	text, isErr := runTool(t, handleFindReferences, map[string]any{
		"repository": "weaver",
		"symbols":    []map[string]any{{"name": "Nope", "path": "a.go"}, {"name": "Real", "path": "r.go"}},
	})
	if isErr {
		t.Fatalf("a failed symbol with a good one is not an error result: %s", text)
	}
	for _, want := range []string{"## Nope (a.go)\n\nFAILED: ", "error_key symbol_not_found", "## Real (r.go) · main", "2:Real()"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestFindReferences_ARepositoryRefusalStopsIt(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	api.on(codeRoute(codeRepoWeaverID, "symbols/references"), func(w http.ResponseWriter, _ *http.Request) {
		writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_busy", "code intelligence is busy")
	})
	text, isErr := runTool(t, handleFindReferences, map[string]any{
		"repository": "weaver",
		"symbols": []map[string]any{
			{"name": "A", "path": "a.go"}, {"name": "B", "path": "b.go"}, {"name": "C", "path": "c.go"},
		},
	})
	if !isErr {
		t.Errorf("no symbol answered, so the result is an error: %s", text)
	}
	if n := len(api.sent(codeRoute(codeRepoWeaverID, "symbols/references"))); n != 1 {
		t.Errorf("made %d requests, want 1: the rest are not sent", n)
	}
	for _, want := range []string{
		"Code intelligence stopped answering for this repository: ", "error_key code_intelligence_busy",
		"Not answered: A (a.go), B (b.go), C (c.go). Use search_code now, or retry in a minute.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestFindReferences_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	twentyOne := make([]map[string]any, 21)
	for i := range twentyOne {
		twentyOne[i] = map[string]any{"name": fmt.Sprintf("S%d", i), "path": "a.go"}
	}
	one := []map[string]any{{"name": "A", "path": "a.go"}}
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"no repository", map[string]any{"symbols": one}, "repository is required"},
		{"no symbols", map[string]any{"repository": "weaver"}, "symbols"},
		{"a symbol without a name", map[string]any{"repository": "weaver", "symbols": []map[string]any{{"path": "a.go"}}}, "no name"},
		{"a symbol without a path", map[string]any{"repository": "weaver", "symbols": []map[string]any{{"name": "A", "path": "/"}}}, "no path"},
		{"21 symbols", map[string]any{"repository": "weaver", "symbols": twentyOne}, "at most 20"},
		{"symbols as a string", map[string]any{"repository": "weaver", "symbols": "A"}, "invalid arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			text, isErr := runTool(t, handleFindReferences, tc.args)
			if !isErr {
				t.Errorf("want an error result, got: %s", text)
			}
			if !strings.Contains(text, tc.want) {
				t.Errorf("error lacks %q: %s", tc.want, text)
			}
			if reqs := api.requests(); len(reqs) != 0 {
				t.Errorf("made requests before refusing: %v", reqs)
			}
		})
	}
}

func TestFindReferences_ContextIsDroppedBeforeFiles(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	long := strings.Repeat("context line of some length ", 12)
	var refs []map[string]any
	for i := 0; i < 200; i++ {
		path := fmt.Sprintf("pkg/dir%02d/file.go", i%60)
		line := 20 + i*10
		text := fmt.Sprintf("\tuse(Symbol, %d)", i)
		refs = append(refs, referenceJSON(path, line, text,
			[]string{long, long}, []string{long, long}, enclosingJSON("Function", "f", 1, 5000)))
	}
	serveReferences(api, codeRepoWeaverID, map[string]any{"Symbol": referencesAnswer(refs...)})
	text, isErr := runTool(t, handleFindReferences, map[string]any{
		"repository": "weaver", "symbols": []map[string]any{{"name": "Symbol", "path": "a.go"}},
	})
	if isErr {
		t.Fatalf("error result: %.300s", text)
	}
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	// Without context all 60 files fit, so none may be left out for it.
	if !strings.Contains(text, "the context of 60 files, to fit") {
		t.Errorf("the trailer must say the context of every file was left out:\n%s", text[max(0, len(text)-1500):])
	}
	if strings.Contains(text, "files with references not shown") {
		t.Errorf("a file was left out although all fit without context:\n%s", text[max(0, len(text)-1500):])
	}
	// Every file shown keeps every reference line it has.
	shown := map[string]bool{}
	for _, r := range refs {
		path := r["path"].(string)
		line := fmt.Sprintf("%d:%s\n", r["line"], r["text"])
		if strings.Contains(text, "### "+path+"\n") || strings.Contains(text, "### "+path+" (context left out to fit)\n") {
			shown[path] = true
			if !strings.Contains(text, line) {
				t.Fatalf("a shown file lacks its reference line %q", line)
			}
		}
	}
	if len(shown) != 60 {
		t.Errorf("%d of 60 files are shown", len(shown))
	}
	for _, r := range refs {
		if line := fmt.Sprintf("%d:%s\n", r["line"], r["text"]); !strings.Contains(text, line) {
			t.Fatalf("a reference line is missing: %q", line)
		}
	}
}

func TestFindReferences_NoneAndTruncated(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	cut := referencesAnswer(referenceJSON("a.go", 1, "X()", nil, nil, nil))
	cut["truncated"] = true
	serveReferences(api, codeRepoWeaverID, map[string]any{"Many": cut})
	text, isErr := runTool(t, handleFindReferences, map[string]any{
		"repository": "weaver",
		"symbols":    []map[string]any{{"name": "None", "path": "a.go"}, {"name": "Many", "path": "a.go"}},
	})
	if isErr {
		t.Fatalf("no references is not an error: %s", text)
	}
	for _, want := range []string{"## None (a.go) · main (0123456)", "\nNo references.\n\n", "The API cut this list: it holds the first 200 references.\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestFindReferences_FilesAndSymbolsThatDoNotFitAreNamed(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	wide := strings.Repeat("w", 1000)
	byName := map[string]any{}
	var symbols []map[string]any
	for s := 0; s < 20; s++ {
		name := fmt.Sprintf("S%02d", s)
		symbols = append(symbols, map[string]any{"name": name, "path": "a.go"})
		var refs []map[string]any
		for i := 0; i < 30; i++ { // 15 files with two long reference lines each
			refs = append(refs, referenceJSON(fmt.Sprintf("pkg/f%02d.go", i/2), 10+i, wide, nil, nil, nil))
		}
		byName[name] = referencesAnswer(refs...)
	}
	serveReferences(api, codeRepoWeaverID, byName)
	text, isErr := runTool(t, handleFindReferences, map[string]any{"repository": "weaver", "symbols": symbols})
	if isErr {
		t.Fatalf("error result: %.300s", text)
	}
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	trailer := text[strings.LastIndex(text, "\n---\n"):]
	order := []string{
		"the call that returns the rest: find_references {\"repository\":\"weaver\",\"symbols\":[{\"name\":\"S02\"",
		"- to see the files not shown: read_code a file named below, or search_code the name with path\n",
		"S01 (a.go): ", " files with references not shown: pkg/f",
	}
	last := -1
	for _, want := range order {
		at := strings.Index(trailer, want)
		if at < 0 {
			t.Fatalf("trailer lacks %q:\n%s", want, trailer)
		}
		if at < last {
			t.Errorf("the call to the rest must come before the notes about files:\n%s", trailer)
		}
		last = at
	}
	if strings.Contains(text, "## S19 (a.go)") {
		t.Errorf("a symbol that was not reached is printed")
	}
}

// fillTo calibrates a result to the byte: it returns the pad that leaves left
// bytes of room once a call has printed its text with no trailer. run(pad)
// must print a text that grows by exactly pad, with no trailer when pad is 0.
func fillTo(t *testing.T, left int, run func(pad int) string) int {
	t.Helper()
	pad := maxResultChars - trailerReserve - left - len(run(0))
	if pad < 0 {
		t.Fatalf("the unpadded result is already over the room")
	}
	return pad
}

func TestGetSymbols_AStopWithNoRoomGoesToTheTrailerAsOneLine(t *testing.T) {
	run := func(pad int, paths ...string) string {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		api.on(codeRoute(codeRepoWeaverID, "symbols"), func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("path") == "a.go" {
				name := "A" + strings.Repeat("x", pad)
				writeAPIData(w, symbolsAnswer("a.go", symbolJSON("Function", name, name, 1, 3)), nil)
				return
			}
			writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_warming", "code intelligence is warming up")
		})
		text, _ := runTool(t, handleGetSymbols, map[string]any{"repository": "weaver", "paths": paths})
		return text
	}
	pad := fillTo(t, 5, func(pad int) string { return run(pad, "a.go") })
	text := run(pad, "a.go", "b.go", "c.go")
	trailer := text[strings.LastIndex(text, "\n---\n"):]
	want := "- Code intelligence stopped answering for this repository: code intelligence is warming up " +
		"(HTTP 503, error_key code_intelligence_warming). Use search_code now, or retry in a minute. Not answered: b.go, c.go.\n"
	if !strings.Contains(trailer+"\n", want) {
		t.Errorf("trailer lacks the stop on one line:\n%s", trailer)
	}
}

func TestFindReferences_AStopWithNoRoomGoesToTheTrailerAsOneLine(t *testing.T) {
	run := func(pad int, symbols ...map[string]any) string {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		api.on(codeRoute(codeRepoWeaverID, "symbols/references"), func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("name") == "S0" {
				writeAPIData(w, referencesAnswer(referenceJSON("x.go", 1, "X"+strings.Repeat("x", pad), nil, nil, nil)), nil)
				return
			}
			writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_busy", "code intelligence is busy")
		})
		text, _ := runTool(t, handleFindReferences, map[string]any{"repository": "weaver", "symbols": symbols})
		return text
	}
	var symbols []map[string]any
	for i := 0; i < 15; i++ {
		symbols = append(symbols, map[string]any{"name": fmt.Sprintf("S%d", i), "path": fmt.Sprintf("pkg/some/dir/file%02d.go", i)})
	}
	pad := fillTo(t, 5, func(pad int) string { return run(pad, symbols[0]) })
	text := run(pad, symbols...)
	trailer := text[strings.LastIndex(text, "\n---\n"):]
	wantHead := "- Code intelligence stopped answering for this repository: code intelligence is busy " +
		"(HTTP 503, error_key code_intelligence_busy). Use search_code now, or retry in a minute. Not answered: S1 (pkg/some/dir/file01.go), "
	if !strings.Contains(trailer, wantHead) {
		t.Errorf("trailer lacks the stop with its advice before the list:\n%s", trailer)
	}
	for _, want := range []string{"S14 (pkg/some/dir/file14.go)."} {
		if !strings.Contains(trailer, want) {
			t.Errorf("the 14 symbols not answered must all be named; trailer lacks %q:\n%s", want, trailer)
		}
	}
}

func TestFindSymbols_BodiesAreAllDroppedBeforeAnyNameIsLeftOut(t *testing.T) {
	bodies := func(prefix string, n, size int) []map[string]any {
		var symbols []map[string]any
		for i := 0; i < n; i++ {
			symbols = append(symbols, foundSymbol("Function", fmt.Sprintf("%s%d", prefix, i), "pkg/a.go", 1, 9, strPtr(strings.Repeat("x", size))))
		}
		return symbols
	}
	t.Run("a later name", func(t *testing.T) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		// A's bodies fill the room but for a few bytes, too few for B's lines.
		serveFindSymbols(api, codeRepoWeaverID, map[string]any{
			"A": findAnswer(bodies("A", 10, 3745)...), "B": findAnswer(bodies("B", 5, 400)...),
		})
		text, isErr := runTool(t, handleFindSymbols, map[string]any{
			"names": []string{"A", "B"}, "repositories": []string{"weaver"}, "body": true,
		})
		if isErr {
			t.Fatalf("error result: %.300s", text)
		}
		if len(text) > maxResultChars {
			t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
		}
		for _, n := range []string{"A", "B"} {
			for i := 0; i < map[string]int{"A": 10, "B": 5}[n]; i++ {
				if want := fmt.Sprintf("Function %s%d · pkg/a.go:1-9", n, i); !strings.Contains(text, want) {
					t.Errorf("result lacks the symbol line %q", want)
				}
			}
		}
		if strings.Contains(text, "not shown") || strings.Contains(text, "the call that returns the rest") {
			t.Errorf("a name was left out although every symbol line fits:\n%s", text[max(0, len(text)-800):])
		}
		if !strings.Contains(text, "the bodies of ") {
			t.Errorf("the trailer must say bodies were left out:\n%s", text[max(0, len(text)-800):])
		}
	})
	t.Run("a later repository", func(t *testing.T) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		serveFindSymbols(api, codeRepoWeaverID, map[string]any{"A": findAnswer(bodies("W", 10, 3745)...)})
		serveFindSymbols(api, codeRepoLoomID, map[string]any{"A": findAnswer(bodies("L", 5, 400)...)})
		text, isErr := runTool(t, handleFindSymbols, map[string]any{
			"names": []string{"A"}, "repositories": []string{"weaver", "loom"}, "body": true,
		})
		if isErr {
			t.Fatalf("error result: %.300s", text)
		}
		if len(text) > maxResultChars {
			t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
		}
		for _, want := range []string{"## acme/loom", "Function L0 · pkg/a.go:1-9", "Function L4 · pkg/a.go:1-9", "Function W9 · pkg/a.go:1-9"} {
			if !strings.Contains(text, want) {
				t.Errorf("result lacks %q:\n%s", want, text[max(0, len(text)-800):])
			}
		}
		if strings.Contains(text, "not shown") {
			t.Errorf("a repository was left out although every symbol line fits:\n%s", text[max(0, len(text)-800):])
		}
	})
}

func TestFindSymbols_ARepositoryWhoseHeadingDoesNotFitIsAccountedFor(t *testing.T) {
	run := func(pad int, loom func(w http.ResponseWriter, r *http.Request), repos ...string) (string, bool) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		name := "F" + strings.Repeat("x", pad)
		serveFindSymbols(api, codeRepoWeaverID, map[string]any{"Fill": findAnswer(foundSymbol("Function", name, "f.go", 1, 2, nil))})
		api.on(codeRoute(codeRepoLoomID, "symbols/find"), loom)
		return runTool(t, handleFindSymbols, map[string]any{"names": []string{"Fill"}, "repositories": repos})
	}
	pad := fillTo(t, 5, func(pad int) string {
		text, _ := run(pad, nil, "weaver")
		return text
	})
	t.Run("one that refused", func(t *testing.T) {
		text, isErr := run(pad, func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_warming", "code intelligence is warming up")
		}, "weaver", "loom")
		if isErr {
			t.Fatalf("weaver answered, so the result is not an error: %.300s", text)
		}
		trailer := text[strings.LastIndex(text, "\n---\n"):]
		for _, want := range []string{
			`- the call that returns the rest: find_symbols {"names":["Fill"],"repositories":["acme/loom"]}` + "\n",
			"- acme/loom: Code intelligence stopped answering for this repository: code intelligence is warming up " +
				"(HTTP 503, error_key code_intelligence_warming). Use search_code now, or retry in a minute. Not answered: Fill.",
		} {
			if !strings.Contains(trailer, want) {
				t.Errorf("trailer lacks %q:\n%s", want, trailer)
			}
		}
		if strings.Contains(trailer, "(0 symbols)") {
			t.Errorf("a repository that refused has no results to report:\n%s", trailer)
		}
	})
	t.Run("one that answered", func(t *testing.T) {
		text, _ := run(pad, func(w http.ResponseWriter, _ *http.Request) {
			writeAPIData(w, findAnswer(foundSymbol("Function", "Fill", "l.go", 1, 2, nil)), nil)
		}, "weaver", "loom")
		trailer := text[strings.LastIndex(text, "\n---\n"):]
		for _, want := range []string{
			`- the call that returns the rest: find_symbols {"names":["Fill"],"repositories":["acme/loom"]}` + "\n",
			`- acme/loom: heading and answers not shown: "Fill" (1 symbol)`,
		} {
			if !strings.Contains(trailer, want) {
				t.Errorf("trailer lacks %q:\n%s", want, trailer)
			}
		}
	})
}

func TestSymbolTools_AServerWithoutTheRoutesSaysSo(t *testing.T) {
	const note = "This Weaver server has no symbol routes (it is older than the symbol tools). Use search_code."
	notFound := func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }
	cases := []struct {
		name    string
		route   string
		handler func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
		args    map[string]any
		want    string
	}{
		{"get_symbols", "symbols", handleGetSymbols,
			map[string]any{"repository": "weaver", "paths": []string{"a.go", "b.go"}}, "Not answered: a.go, b.go."},
		{"find_symbols", "symbols/find", handleFindSymbols,
			map[string]any{"names": []string{"A", "B"}, "repositories": []string{"weaver"}}, "Not answered: A, B."},
		{"find_references", "symbols/references", handleFindReferences,
			map[string]any{"repository": "weaver", "symbols": []map[string]any{{"name": "A", "path": "a.go"}, {"name": "B", "path": "b.go"}}},
			"Not answered: A (a.go), B (b.go)."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveCodeRepos(api)
			api.on(codeRoute(codeRepoWeaverID, tc.route), notFound)
			text, isErr := runTool(t, tc.handler, tc.args)
			if !isErr {
				t.Errorf("nothing answered, so the result is an error: %s", text)
			}
			for _, want := range []string{note, tc.want} {
				if !strings.Contains(text, want) {
					t.Errorf("result lacks %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, "HTTP 404") || strings.Contains(text, "stopped answering") {
				t.Errorf("the raw 404 is not for the model:\n%s", text)
			}
			if n := len(api.sent(codeRoute(codeRepoWeaverID, tc.route))); n != 1 {
				t.Errorf("made %d requests, want 1: the rest are not sent", n)
			}
		})
	}
}

func TestFindSymbols_PairsAreCountedOverDistinctRepositories(t *testing.T) {
	names := make([]string, 11)
	for i := range names {
		names[i] = fmt.Sprintf("N%d", i)
	}
	t.Run("a repository named twice is 11 pairs", func(t *testing.T) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		serveFindSymbols(api, codeRepoWeaverID, map[string]any{})
		text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": names, "repositories": []string{"weaver", " weaver "}})
		if isErr {
			t.Fatalf("11 pairs are under the limit: %s", text)
		}
		if n := len(api.sent(codeRoute(codeRepoWeaverID, "symbols/find"))); n != 11 {
			t.Errorf("made %d requests, want 11", n)
		}
	})
	t.Run("a blank repository is refused before any request", func(t *testing.T) {
		api := newFakeAPI(t)
		text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"A"}, "repositories": []string{"weaver", "  "}})
		if !isErr || !strings.Contains(text, "a repository is blank") {
			t.Errorf("want the blank repository refused, got (%v): %s", isErr, text)
		}
		if reqs := api.requests(); len(reqs) != 0 {
			t.Errorf("made requests before refusing: %v", reqs)
		}
	})
}

// A repository that will never answer (code intelligence off, no supported
// language, a server without the routes) is not asked again by the call that
// returns the rest of a cut result; one that was only busy is.
func TestFindSymbols_TheRestCallLeavesOutARepositoryThatWillNeverAnswer(t *testing.T) {
	var many []map[string]any
	for i := 0; i < 1000; i++ { // the API cuts a find at 100; the fake need not
		many = append(many, foundSymbol("Function", fmt.Sprintf("ASymbolWithAVeryLongDescriptiveNameNumber%03d", i), "pkg/some/deep/dir/file.go", i*10+1, i*10+9, nil))
	}
	cases := []struct {
		name string
		loom func(w http.ResponseWriter, r *http.Request)
		// want is the rest call as the trailer prints it.
		want string
	}{
		{"off", func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusConflict, "code_intelligence_off", "code intelligence is off for this repository")
		}, `{"names":["Many"],"repositories":["acme/weaver"],"substring":true}`},
		{"unsupported", func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusConflict, "code_intelligence_unsupported", "no supported language in this repository")
		}, `{"names":["Many"],"repositories":["acme/weaver"],"substring":true}`},
		{"routes missing", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) },
			`{"names":["Many"],"repositories":["acme/weaver"],"substring":true}`},
		{"warming", func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_warming", "code intelligence is warming up")
		}, `{"names":["Many","Few"],"repositories":["acme/weaver","acme/loom"],"substring":true}`},
		{"busy", func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_busy", "code intelligence is busy")
		}, `{"names":["Many","Few"],"repositories":["acme/weaver","acme/loom"],"substring":true}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveCodeRepos(api)
			serveFindSymbols(api, codeRepoWeaverID, map[string]any{
				"Many": findAnswer(many...),
				"Few":  findAnswer(foundSymbol("Function", "Few", "f.go", 1, 2, nil)),
			})
			api.on(codeRoute(codeRepoLoomID, "symbols/find"), tc.loom)
			text, isErr := runTool(t, handleFindSymbols, map[string]any{
				"names": []string{"Many", "Few"}, "repositories": []string{"weaver", "loom"}, "substring": true,
			})
			if isErr {
				t.Fatalf("weaver answered, so the result is not an error: %.300s", text)
			}
			trailer := text[strings.LastIndex(text, "\n---\n"):]
			if want := "- the call that returns the rest: find_symbols " + tc.want + "\n"; !strings.Contains(trailer+"\n", want) {
				t.Errorf("trailer lacks %q:\n%s", want, trailer)
			}
		})
	}

	t.Run("nothing but a refusal left", func(t *testing.T) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		serveFindSymbols(api, codeRepoWeaverID, map[string]any{"Fill": findAnswer(foundSymbol("Function", "Fill", "f.go", 1, 2, nil))})
		api.on(codeRoute(codeRepoLoomID, "symbols/find"), func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusConflict, "code_intelligence_off", "code intelligence is off for this repository")
		})
		text, isErr := runTool(t, handleFindSymbols, map[string]any{"names": []string{"Fill"}, "repositories": []string{"weaver", "loom"}})
		if isErr {
			t.Fatalf("weaver answered, so the result is not an error: %.300s", text)
		}
		if strings.Contains(text, "the call that returns the rest") {
			t.Errorf("a call that asks only a repository that refused for good:\n%s", text)
		}
	})
}

func TestFindReferences_ASymbolWhoseContextWouldFillTheResultDoesNotCrowdOutTheNext(t *testing.T) {
	run := func(pad int, symbols ...string) string {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		var first, second []map[string]any
		line := strings.Repeat("c", 150)
		for i := 0; i < 40; i++ {
			before := []string{line, line}
			if i == 0 {
				before[0] += strings.Repeat("p", pad)
			}
			first = append(first, referenceJSON(fmt.Sprintf("pkg/one/f%02d.go", i), 100, fmt.Sprintf("\tuse(S1, %d)", i), before, []string{line, line}, nil))
		}
		for i := 0; i < 70; i++ {
			second = append(second, referenceJSON(fmt.Sprintf("pkg/two/f%02d.go", i), 10, fmt.Sprintf("\tuse(S2, %d)", i), nil, nil, nil))
		}
		serveReferences(api, codeRepoWeaverID, map[string]any{"S1": referencesAnswer(first...), "S2": referencesAnswer(second...)})
		var asked []map[string]any
		for _, s := range symbols {
			asked = append(asked, map[string]any{"name": s, "path": "a.go"})
		}
		text, isErr := runTool(t, handleFindReferences, map[string]any{"repository": "weaver", "symbols": asked})
		if isErr {
			t.Fatalf("error result: %.300s", text)
		}
		return text
	}
	// With S1 alone its context fills the result to within 1,000 bytes, and
	// the bare lines of S2 need about twice that.
	pad := fillTo(t, 1000, func(pad int) string { return run(pad, "S1") })
	text := run(pad, "S1", "S2")
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	for i := 0; i < 40; i++ {
		if want := fmt.Sprintf("100:\tuse(S1, %d)\n", i); !strings.Contains(text, want) {
			t.Fatalf("S1's reference line %q is missing", want)
		}
	}
	for i := 0; i < 70; i++ {
		if want := fmt.Sprintf("10:\tuse(S2, %d)\n", i); !strings.Contains(text, want) {
			t.Fatalf("S2's reference line %q is missing (the context of S1 took its room):\n%s", want, text[max(0, len(text)-800):])
		}
	}
	trailer := text[strings.LastIndex(text, "\n---\n"):]
	if !strings.Contains(trailer, "the context of 40 files, to fit (their reference lines are shown)") {
		t.Errorf("the trailer must say S1's context was left out:\n%s", trailer)
	}
	if strings.Contains(text, "the call that returns the rest") {
		t.Errorf("every symbol was reached, so no call to the rest:\n%s", trailer)
	}
}

// A cut result with a stop and a long call to the rest keeps the stop's note
// whole: the call shortens its target list to make room for it.
func TestFindReferences_AStopNoteSurvivesALongCallToTheRest(t *testing.T) {
	path := func(i int) string {
		return fmt.Sprintf("internal/some/deeply/nested/package/with/long/directory/names/for/tests/dir%02d/file%02d.go", i, i)
	}
	run := func(pad int, n int) string {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		api.on(codeRoute(codeRepoWeaverID, "symbols/references"), func(w http.ResponseWriter, r *http.Request) {
			switch name := r.URL.Query().Get("name"); name {
			case "S0":
				writeAPIData(w, referencesAnswer(referenceJSON("x.go", 1, "X"+strings.Repeat("x", pad), nil, nil, nil)), nil)
			case "S11":
				writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_busy", "code intelligence is busy")
			default:
				writeAPIData(w, referencesAnswer(referenceJSON("y.go", 1, "Y", nil, nil, nil)), nil)
			}
		})
		var symbols []map[string]any
		for i := 0; i < n; i++ {
			symbols = append(symbols, map[string]any{"name": fmt.Sprintf("S%d", i), "path": path(i)})
		}
		text, _ := runTool(t, handleFindReferences, map[string]any{"repository": "weaver", "symbols": symbols})
		return text
	}
	// S0 fills the result, S1 to S10 answer but are not reached, S11 refuses
	// and S12 to S19 are never asked.
	pad := fillTo(t, 5, func(pad int) string { return run(pad, 1) })
	text := run(pad, 20)
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	trailer := text[strings.LastIndex(text, "\n---\n"):]
	if strings.Contains(trailer, "(more was left out)") {
		t.Errorf("the trailer overflowed:\n%s", trailer)
	}
	stop := strings.Index(trailer, "- Code intelligence stopped answering for this repository: code intelligence is busy "+
		"(HTTP 503, error_key code_intelligence_busy). Use search_code now, or retry in a minute. Not answered: S11 (")
	if stop < 0 {
		t.Fatalf("trailer lacks the stop's note:\n%s", trailer)
	}
	// The note ends its line with the last name it can list, whole.
	line, _, _ := strings.Cut(trailer[stop:], "\n")
	if !strings.HasSuffix(line, ".") || !strings.Contains(line, "S19 (") && !strings.Contains(line, " more.") {
		t.Errorf("the stop's note is cut: %s", line)
	}
	// The ten symbols not reached make a call too long to print whole beside
	// the note, so the call asks the first of them and a line names the rest.
	var notReached []findReferencesSymbol
	for i := 1; i <= 10; i++ {
		notReached = append(notReached, findReferencesSymbol{Name: fmt.Sprintf("S%d", i), Path: path(i)})
	}
	var call findReferencesArgs
	at := restCallIn(t, trailer, "- the call that returns the rest: find_references ", &call)
	if at < stop {
		t.Errorf("the call to the rest must follow the stop's note:\n%s", trailer)
	}
	k := len(call.Symbols)
	if call.Repository != "weaver" || k == 0 || k >= len(notReached) || !slices.Equal(call.Symbols, notReached[:k]) {
		t.Fatalf("the call must ask the first symbols not reached, in order: %+v", call)
	}
	want := fmt.Sprintf("- %d more symbols were left out of that call: %s", len(notReached)-k, notReached[k].label())
	if more := strings.Index(trailer, want); more < at || !strings.Contains(trailer[more:], "; ask for them next") {
		t.Errorf("trailer lacks %q after the call:\n%s", want, trailer)
	}
}

// restCallIn finds the line of trailer that starts with prefix, decodes the
// call after it into call and returns where the line starts. It fails the
// test when there is no such line or the call is not valid JSON.
func restCallIn(t *testing.T, trailer, prefix string, call any) int {
	t.Helper()
	at := strings.Index(trailer, prefix)
	if at < 0 {
		t.Fatalf("a cut result must end with the call that returns the rest (%q):\n%s", prefix, trailer)
	}
	raw, _, _ := strings.Cut(trailer[at+len(prefix):], "\n")
	if err := json.Unmarshal([]byte(raw), call); err != nil {
		t.Fatalf("the call is not valid JSON (%v): %s", err, raw)
	}
	return at
}

// A repository that stopped with no room for its note in the result gets the
// note in the trailer ahead of the call to the rest. When both do not fit the
// call shrinks to the names that fit, whole, and a line names the others; when
// not even one name fits, the names are listed and the model asked to call again.
func TestFindSymbols_AStopNoteSurvivesALongCallToTheRest(t *testing.T) {
	stopLine := "- acme/loom: Code intelligence stopped answering for this repository: code intelligence is warming up " +
		"(HTTP 503, error_key code_intelligence_warming). Use search_code now, or retry in a minute. Not answered: "
	// trailerOf runs the tool over weaver, which fills the result, and loom,
	// which is warming, with n names of size bytes each.
	trailerOf := func(t *testing.T, n, size int) (names []string, trailer string) {
		t.Helper()
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("Name%02d", i)
			names = append(names, name+strings.Repeat("L", size-len(name)))
		}
		run := func(pad int, repos ...string) string {
			api := newFakeAPI(t)
			serveCodeRepos(api)
			serveFindSymbols(api, codeRepoWeaverID, map[string]any{
				names[0]: findAnswer(foundSymbol("Function", "F"+strings.Repeat("x", pad), "f.go", 1, 2, nil)),
			})
			api.on(codeRoute(codeRepoLoomID, "symbols/find"), func(w http.ResponseWriter, _ *http.Request) {
				writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_warming", "code intelligence is warming up")
			})
			text, _ := runTool(t, handleFindSymbols, map[string]any{"names": names, "repositories": repos})
			return text
		}
		pad := fillTo(t, 5, func(pad int) string { return run(pad, "weaver") })
		text := run(pad, "weaver", "loom")
		return names, text[strings.LastIndex(text, "\n---\n"):]
	}
	wantStop := func(t *testing.T, trailer string, first string) int {
		t.Helper()
		if strings.Contains(trailer, "(more was left out)") {
			t.Errorf("the trailer overflowed:\n%s", trailer)
		}
		stop := strings.Index(trailer, stopLine+first)
		if stop < 0 {
			t.Fatalf("trailer lacks the stop's note:\n%s", trailer)
		}
		line, _, _ := strings.Cut(trailer[stop:], "\n")
		if !strings.HasSuffix(line, ".") {
			t.Errorf("the stop's note is cut: %s", line)
		}
		return stop
	}

	t.Run("a call over the names that fit", func(t *testing.T) {
		names, trailer := trailerOf(t, 10, 100) // the whole call is about 1,100 bytes
		stop := wantStop(t, trailer, names[0]+", ")
		const prefix = "- the call that returns the rest: find_symbols "
		at := strings.Index(trailer, prefix)
		if at < 0 {
			t.Fatalf("a cut result must end with a call that returns the rest:\n%s", trailer)
		}
		if at < stop {
			t.Errorf("the call to the rest must follow the stop's note:\n%s", trailer)
		}
		raw, _, _ := strings.Cut(trailer[at+len(prefix):], "\n")
		var call findSymbolsCall
		if err := json.Unmarshal([]byte(raw), &call); err != nil {
			t.Fatalf("the call is not valid JSON (%v): %s", err, raw)
		}
		k := len(call.Names)
		if k == 0 || k >= len(names) || !slices.Equal(call.Names, names[:k]) || !slices.Equal(call.Repositories, []string{"acme/loom"}) {
			t.Errorf("the call must ask the first names, in order, of loom: %+v", call)
		}
		want := fmt.Sprintf("- %d more names were left out of that call: ", len(names)-k)
		if !strings.Contains(trailer, want) || !strings.Contains(trailer, names[k]) {
			t.Errorf("trailer lacks %q naming %s:\n%s", want, names[k], trailer)
		}
	})

	t.Run("not one name fits", func(t *testing.T) {
		names, trailer := trailerOf(t, 2, 600)
		stop := wantStop(t, trailer, names[0]+" and 1 more.")
		for _, want := range []string{"- names not reached, in acme/loom: " + names[0], "- call find_symbols again with the names not reached, in the order named above"} {
			at := strings.Index(trailer, want)
			if at < 0 || at < stop {
				t.Errorf("trailer lacks %q after the stop's note:\n%s", want, trailer)
			}
		}
		if strings.Contains(trailer, "the call that returns the rest") {
			t.Errorf("a call that does not fit was printed:\n%s", trailer)
		}
	})
}

// A cut get_symbols result with a stop keeps the stop's note whole in the
// trailer, and the call that reads the rest follows it: whole when it fits
// beside the note, else over the first paths not reached with a line naming
// the others.
func TestGetSymbols_AStopNoteSurvivesALongCallToTheRest(t *testing.T) {
	// trailerOf runs the tool over 20 paths of about size bytes: the first
	// file fills the result, files 1 to 10 answer but are not reached, file
	// 11 refuses and files 12 to 19 are never asked.
	trailerOf := func(t *testing.T, size int) (paths []string, trailer string) {
		t.Helper()
		for i := 0; i < 20; i++ {
			p := fmt.Sprintf("dir%02d/file%02d.go", i, i)
			paths = append(paths, strings.Repeat("d", size-len(p)-1)+"/"+p)
		}
		run := func(pad int, n int) string {
			api := newFakeAPI(t)
			serveCodeRepos(api)
			api.on(codeRoute(codeRepoWeaverID, "symbols"), func(w http.ResponseWriter, r *http.Request) {
				switch p := r.URL.Query().Get("path"); p {
				case paths[0]:
					name := "A" + strings.Repeat("x", pad)
					writeAPIData(w, symbolsAnswer(p, symbolJSON("Function", name, name, 1, 3)), nil)
				case paths[11]:
					writeKeyedError(w, http.StatusServiceUnavailable, "code_intelligence_busy", "code intelligence is busy")
				default:
					writeAPIData(w, symbolsAnswer(p, symbolJSON("Function", "B", "B", 1, 3)), nil)
				}
			})
			text, _ := runTool(t, handleGetSymbols, map[string]any{"repository": "weaver", "paths": paths[:n]})
			return text
		}
		pad := fillTo(t, 5, func(pad int) string { return run(pad, 1) })
		text := run(pad, 20)
		if len(text) > maxResultChars {
			t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
		}
		return paths, text[strings.LastIndex(text, "\n---\n"):]
	}
	// wantCall checks the stop's note and the call after it, and returns the
	// paths the call asks for.
	wantCall := func(t *testing.T, paths []string, trailer string) []string {
		t.Helper()
		if strings.Contains(trailer, "(more was left out)") {
			t.Errorf("the trailer overflowed:\n%s", trailer)
		}
		stop := strings.Index(trailer, "- Code intelligence stopped answering for this repository: code intelligence is busy "+
			"(HTTP 503, error_key code_intelligence_busy). Use search_code now, or retry in a minute. Not answered: "+paths[11]+", ")
		if stop < 0 {
			t.Fatalf("trailer lacks the stop's note:\n%s", trailer)
		}
		line, _, _ := strings.Cut(trailer[stop:], "\n")
		if !strings.HasSuffix(line, ".") || !strings.Contains(line, " more.") {
			t.Errorf("the stop's note is cut: %s", line)
		}
		var call getSymbolsArgs
		if at := restCallIn(t, trailer, "- the call that reads the rest: get_symbols ", &call); at < stop {
			t.Errorf("the call to the rest must follow the stop's note:\n%s", trailer)
		}
		k := len(call.Paths)
		if call.Repository != "weaver" || k == 0 || !slices.Equal(call.Paths, paths[1:1+k]) {
			t.Fatalf("the call must ask the first paths not reached, in order: %+v", call)
		}
		return call.Paths
	}

	t.Run("the whole call fits beside the note", func(t *testing.T) {
		paths, trailer := trailerOf(t, 87)
		if asked := wantCall(t, paths, trailer); len(asked) != 10 {
			t.Errorf("the call must ask all ten paths not reached, not %d:\n%s", len(asked), trailer)
		}
		if strings.Contains(trailer, "left out of that call") {
			t.Errorf("a whole call leaves nothing out:\n%s", trailer)
		}
	})

	t.Run("a call over the paths that fit", func(t *testing.T) {
		paths, trailer := trailerOf(t, 160) // the whole call is about 1,670 bytes
		asked := wantCall(t, paths, trailer)
		k := len(asked)
		if k >= 10 {
			t.Fatalf("a call of ten 160-byte paths cannot fit beside the note:\n%s", trailer)
		}
		want := fmt.Sprintf("- %d more paths were left out of that call: %s", 10-k, paths[1+k])
		if more := strings.Index(trailer, want); more < 0 || !strings.Contains(trailer[more:], "; ask for them next") {
			t.Errorf("trailer lacks %q:\n%s", want, trailer)
		}
	})
}
