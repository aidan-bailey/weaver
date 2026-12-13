package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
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
		"symbols shown", "find_symbols", "paths not reached: ", "pkg/file19.go",
		`the call that reads the rest: get_symbols {"repository":"weaver","paths":[`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q (tail: %s)", want, text[max(0, len(text)-1500):])
		}
	}
	if strings.Contains(text, "## pkg/file19.go") {
		t.Errorf("a file that was not reached is printed")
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
