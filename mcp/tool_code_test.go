package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

const (
	codeRepoWeaverID = "c0de0000-0000-0000-0000-000000000001"
	codeRepoLoomID   = "c0de0000-0000-0000-0000-000000000002"
	codeCommit       = "0123456789abcdef0123456789abcdef01234567"
	codeSynced       = "2026-12-03T07:30:00Z"
)

// serveCodeRepos registers the repository list that resolveRepository reads.
func serveCodeRepos(api *fakeAPI) {
	api.data("GET /api/v1/repositories", []map[string]any{
		{"id": codeRepoWeaverID, "name": "weaver", "full_name": "acme/weaver", "url": "https://git.example/acme/weaver"},
		{"id": codeRepoLoomID, "name": "loom", "full_name": "acme/loom", "url": "https://git.example/acme/loom"},
	})
}

// codeRoute is "GET /api/v1/repositories/<id>/<route>".
func codeRoute(id, route string) string {
	return "GET /api/v1/repositories/" + id + "/" + route
}

// writeKeyedError answers with a keyed API error, as the code routes do.
func writeKeyedError(w http.ResponseWriter, status int, key, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "ERROR", "error_key": key, "message": message}})
}

// serveCodeFiles answers the weaver repository's file route from files, keyed
// by path, honouring start_line and end_line. Any other path is a 404
// path_not_found, as a directory is.
func serveCodeFiles(api *fakeAPI, files map[string]string) {
	api.on(codeRoute(codeRepoWeaverID, "file"), func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		content, ok := files[q.Get("path")]
		if !ok {
			writeKeyedError(w, http.StatusNotFound, "path_not_found", "path not found in this ref")
			return
		}
		lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
		start, end := 1, len(lines)
		if s := q.Get("start_line"); s != "" {
			start, _ = strconv.Atoi(s)
		}
		if s := q.Get("end_line"); s != "" {
			if n, _ := strconv.Atoi(s); n < end {
				end = n
			}
		}
		sel := ""
		if start <= end {
			sel = strings.Join(lines[start-1:end], "\n") + "\n"
		} else {
			end = start - 1
		}
		writeAPIData(w, map[string]any{
			"ref": "main", "commit": codeCommit, "path": q.Get("path"), "size": len(content), "binary": false,
			"content": sel, "total_lines": len(lines), "start_line": start, "end_line": end, "truncated": false, "synced_at": codeSynced,
		}, nil)
	})
}

func codeTree(path string, entries ...map[string]any) map[string]any {
	return map[string]any{"ref": "main", "commit": codeCommit, "path": path, "entries": entries, "truncated": false, "synced_at": codeSynced}
}

func TestReadCode_ThreeFilesOneRequestEach(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveCodeFiles(api, map[string]string{
		"a.go":   "package a\n",
		"b.go":   "package b\n\nfunc B() {}\n",
		"c/d.go": "package d\n",
	})
	text, isErr := runTool(t, handleReadCode, map[string]any{
		"repository": "weaver", "ref": "dev",
		"paths": []map[string]any{{"path": "a.go"}, {"path": "b.go", "start_line": 3, "end_line": 3}, {"path": "c/d.go"}},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if n := len(api.sent(codeRoute(codeRepoWeaverID, "file"))); n != 3 {
		t.Errorf("made %d file requests, want 3", n)
	}
	if reqs := api.requests(); len(reqs) != 4 {
		t.Errorf("want the repository list and three file reads, got %v", reqs)
	}
	for _, c := range api.sent(codeRoute(codeRepoWeaverID, "file")) {
		if !strings.Contains(c.Query, "ref=dev") {
			t.Errorf("file request lacks the ref: %s", c.Query)
		}
		if strings.Contains(c.Query, "path=b.go") && (!strings.Contains(c.Query, "start_line=3") || !strings.Contains(c.Query, "end_line=3")) {
			t.Errorf("b.go's range was not sent: %s", c.Query)
		}
		if strings.Contains(c.Query, "path=a.go") && strings.Contains(c.Query, "start_line") {
			t.Errorf("an unset start_line was sent: %s", c.Query)
		}
	}
	for _, want := range []string{"# acme/weaver", "     1\tpackage a", "     3\tfunc B() {}", "Lines 3-3 of 3", "     1\tpackage d",
		"main (0123456)", "Mirror last synced: " + codeSynced} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	a, b, d := strings.Index(text, "## a.go"), strings.Index(text, "## b.go"), strings.Index(text, "## c/d.go")
	if a < 0 || b < a || d < b {
		t.Errorf("paths must print in the order given:\n%s", text)
	}
	if strings.Contains(text, "package b") || strings.Contains(text, "start_line=") || strings.Contains(text, "Left out") {
		t.Errorf("a whole range prints no continuation and nothing else:\n%s", text)
	}
}

func TestReadCode_FileOverTheLimitEndsWithItsStartLineAndNamesUnreadPaths(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	var big strings.Builder
	for i := 1; i <= 3000; i++ {
		fmt.Fprintf(&big, "line %04d of the big file, padded out to a typical length\n", i)
	}
	serveCodeFiles(api, map[string]string{
		"small.go": "package small\n", "big.go": big.String(), "after1.go": "package after1\n", "after2.go": "package after2\n",
	})
	text, isErr := runTool(t, handleReadCode, map[string]any{
		"repository": "acme/weaver",
		"paths":      []map[string]any{{"path": "small.go"}, {"path": "big.go"}, {"path": "after1.go"}, {"path": "after2.go"}},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	last := 0
	for _, m := range regexp.MustCompile(`(?m)^ *(\d+)\tline \d{4} of the big`).FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1])
		last = max(last, n)
	}
	if last == 0 || last >= 3000 {
		t.Fatalf("want big.go cut part-way, last line printed %d", last)
	}
	next := last + 1
	for _, want := range []string{
		"package small",
		fmt.Sprintf("[Cut: lines %d-3000 not shown. Continue with start_line=%d.]", next, next),
		fmt.Sprintf(`{"path":"big.go","start_line":%d},{"path":"after1.go"},{"path":"after2.go"}`, next),
		"paths not reached: after1.go, after2.go",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text[len(text)-1500:])
		}
	}
	if strings.Contains(text, "package after1") {
		t.Errorf("a path not reached must not be printed")
	}

	// The continuation starts exactly where the cut left off.
	text, _ = runTool(t, handleReadCode, map[string]any{
		"repository": "acme/weaver", "paths": []map[string]any{{"path": "big.go", "start_line": next}},
	})
	if want := fmt.Sprintf("%6d\tline %04d of", next, next); !strings.Contains(text, want) {
		t.Errorf("continuation lacks %q:\n%s", want, text[:300])
	}
}

// serveCodeTree answers the weaver repository's tree route: src is a
// directory, src/main.go a file, the root lists README.md (and, recursive,
// src/main.go too), and anything else is 404 path_not_found.
func serveCodeTree(api *fakeAPI) {
	api.on(codeRoute(codeRepoWeaverID, "tree"), func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("path") {
		case "src":
			writeAPIData(w, codeTree("src", map[string]any{"path": "src/pkg", "type": "dir"}, map[string]any{"path": "src/main.go", "type": "file", "size": 13}), nil)
		case "src/main.go":
			writeAPIData(w, codeTree("src/main.go", map[string]any{"path": "src/main.go", "type": "file", "size": 13}), nil)
		case "":
			entries := []map[string]any{{"path": "README.md", "type": "file", "size": 5}}
			if q.Get("recursive") == "true" {
				entries = append(entries, map[string]any{"path": "src/main.go", "type": "file", "size": 13})
			}
			writeAPIData(w, codeTree("", entries...), nil)
		default:
			writeKeyedError(w, http.StatusNotFound, "path_not_found", "path not found in this ref")
		}
	})
}

func TestReadCode_DirectoryPathReturnsItsListing(t *testing.T) {
	setup := func(t *testing.T) *fakeAPI {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		serveCodeFiles(api, map[string]string{"src/main.go": "package main\n"})
		serveCodeTree(api)
		return api
	}

	t.Run("a directory falls back from the file route to the tree route", func(t *testing.T) {
		api := setup(t)
		text, isErr := runTool(t, handleReadCode, map[string]any{"repository": "weaver", "paths": []map[string]any{{"path": "src"}}})
		if isErr {
			t.Fatalf("error result: %s", text)
		}
		for _, want := range []string{"## src ·", "Directory, 2 entries", "dir  src/pkg", "file src/main.go (13 bytes)"} {
			if !strings.Contains(text, want) {
				t.Errorf("result lacks %q:\n%s", want, text)
			}
		}
		if f, tr := len(api.sent(codeRoute(codeRepoWeaverID, "file"))), len(api.sent(codeRoute(codeRepoWeaverID, "tree"))); f != 1 || tr != 1 {
			t.Errorf("want one file and one tree request, got %d and %d", f, tr)
		}
	})

	t.Run("the root is listed without trying the file route", func(t *testing.T) {
		for _, root := range []string{"", "/"} {
			api := setup(t)
			text, _ := runTool(t, handleReadCode, map[string]any{"repository": "weaver", "paths": []map[string]any{{"path": root, "recursive": true}}})
			if !strings.Contains(text, "## / ·") || !strings.Contains(text, "file src/main.go") {
				t.Errorf("path %q: want the recursive root listing:\n%s", root, text)
			}
			if n := len(api.sent(codeRoute(codeRepoWeaverID, "file"))); n != 0 {
				t.Errorf("path %q: made %d file requests, want 0", root, n)
			}
		}
	})

	t.Run("recursive on a file reads the file", func(t *testing.T) {
		setup(t)
		text, _ := runTool(t, handleReadCode, map[string]any{"repository": "weaver", "paths": []map[string]any{{"path": "src/main.go", "recursive": true}}})
		if !strings.Contains(text, "     1\tpackage main") {
			t.Errorf("want the file's content:\n%s", text)
		}
	})

	t.Run("a missing path fails with the API's message", func(t *testing.T) {
		setup(t)
		text, isErr := runTool(t, handleReadCode, map[string]any{"repository": "weaver", "paths": []map[string]any{{"path": "nope"}}})
		if !isErr || !strings.Contains(text, "path not found in this ref") {
			t.Errorf("want an error result with the API's message, got %v:\n%s", isErr, text)
		}
		text, isErr = runTool(t, handleReadCode, map[string]any{"repository": "weaver", "paths": []map[string]any{{"path": "nope"}, {"path": "src/main.go"}}})
		if isErr || !strings.Contains(text, "## nope\n\nFAILED") || !strings.Contains(text, "package main") {
			t.Errorf("one readable path: want a result with the failure in it, got %v:\n%s", isErr, text)
		}
	})
}

func TestReadCode_ListingOverTheLimitIsCut(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveCodeFiles(api, map[string]string{"a.go": "package a\n"})
	entries := make([]map[string]any, 3000)
	for i := range entries {
		entries[i] = map[string]any{"path": fmt.Sprintf("pkg/deeply/nested/directory/file%04d.go", i), "type": "file", "size": 100}
	}
	api.data(codeRoute(codeRepoWeaverID, "tree"), codeTree("", entries...))
	text, _ := runTool(t, handleReadCode, map[string]any{"repository": "weaver", "paths": []map[string]any{{"path": ""}, {"path": "a.go"}}})
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	for _, want := range []string{"of 3000 entries shown. List a narrower path", "/: the listing was cut", "paths not reached: a.go"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text[len(text)-800:])
		}
	}
}

func TestReadCode_LineLongerThanTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveCodeFiles(api, map[string]string{"min.js": strings.Repeat("x", 60000) + "\nsecond\n"})
	text, _ := runTool(t, handleReadCode, map[string]any{"repository": "weaver", "paths": []map[string]any{{"path": "min.js"}}})
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if !strings.Contains(text, "[Line 1 is cut:") || !strings.Contains(text, "Continue with start_line=2.") {
		t.Errorf("want the long line cut and the next line named:\n%s", text[len(text)-600:])
	}
}

func TestReadCode_BranchesListsBranchesAndTags(t *testing.T) {
	api := newFakeAPI(t) // a UUID needs no repository list
	api.data(codeRoute(codeRepoWeaverID, "branches"), map[string]any{
		"default_branch": "main",
		"branches":       []map[string]any{{"name": "dev", "commit": "aaaaaaaaaaaa"}, {"name": "main", "commit": "bbbbbbbbbbbb"}},
		"tags":           []map[string]any{{"name": "v1.0", "commit": "cccccccccccc"}},
		"truncated":      true, "synced_at": codeSynced,
	})
	text, isErr := runTool(t, handleReadCode, map[string]any{"repository": codeRepoWeaverID, "branches": true})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"Default branch: main", "- main bbbbbbb (default)", "- dev aaaaaaa\n", "Tags (1):", "- v1.0 ccccccc", "cut these lists short", "Mirror last synced: " + codeSynced} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestReadCode_BinaryEmptyAndPastTheEnd(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	api.on(codeRoute(codeRepoWeaverID, "file"), func(w http.ResponseWriter, r *http.Request) {
		base := map[string]any{"ref": "main", "commit": codeCommit, "path": r.URL.Query().Get("path"), "synced_at": nil}
		switch r.URL.Query().Get("path") {
		case "logo.png":
			base["binary"], base["size"] = true, 2048
		case "empty.txt":
			base["content"], base["total_lines"], base["start_line"], base["end_line"] = "", 0, 1, 0
		case "short.txt":
			base["content"], base["total_lines"], base["start_line"], base["end_line"] = "", 12, 50, 49
		case "one.txt":
			base["content"], base["total_lines"], base["start_line"], base["end_line"] = "", 1, 50, 49
		}
		writeAPIData(w, base, nil)
	})
	text, _ := runTool(t, handleReadCode, map[string]any{"repository": "weaver", "paths": []map[string]any{
		{"path": "logo.png"}, {"path": "empty.txt"}, {"path": "short.txt", "start_line": 50}, {"path": "one.txt", "start_line": 50},
	}})
	for _, want := range []string{"This file is binary (2048 bytes)", "The file is empty.", "No lines in that range; the file has 12 lines.",
		"No lines in that range; the file has 1 line.", "Mirror last synced: unknown"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\t") {
		t.Errorf("no numbered content expected:\n%s", text)
	}
}

func TestReadCode_Errors(t *testing.T) {
	t.Run("the API's message is surfaced", func(t *testing.T) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		api.on(codeRoute(codeRepoWeaverID, "file"), func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusConflict, "mirror_not_ready", "the repository mirror is not ready yet")
		})
		api.on(codeRoute(codeRepoWeaverID, "branches"), func(w http.ResponseWriter, _ *http.Request) {
			writeKeyedError(w, http.StatusConflict, "mirror_not_ready", "the repository mirror is not ready yet")
		})
		text, isErr := runTool(t, handleReadCode, map[string]any{"repository": "weaver", "branches": true, "paths": []map[string]any{{"path": "a.go"}}})
		if !isErr || strings.Count(text, "the repository mirror is not ready yet") != 2 {
			t.Errorf("want an error result naming each failure, got %v:\n%s", isErr, text)
		}
	})

	t.Run("an unknown repository names the candidates", func(t *testing.T) {
		api := newFakeAPI(t)
		serveCodeRepos(api)
		text, isErr := runTool(t, handleReadCode, map[string]any{"repository": "wevaer", "paths": []map[string]any{{"path": "a.go"}}})
		if !isErr || !strings.Contains(text, "acme/weaver") || !strings.Contains(text, "acme/loom") {
			t.Errorf("want an error with the candidates, got %v: %s", isErr, text)
		}
	})

	t.Run("bad arguments make no request", func(t *testing.T) {
		api := newFakeAPI(t)
		many := make([]map[string]any, 201)
		for i := range many {
			many[i] = map[string]any{"path": fmt.Sprintf("f%d", i)}
		}
		for name, args := range map[string]map[string]any{
			"no repository":       {"paths": []map[string]any{{"path": "a"}}},
			"nothing to read":     {"repository": "weaver"},
			"negative start_line": {"repository": "weaver", "paths": []map[string]any{{"path": "a", "start_line": -1}}},
			"end before start":    {"repository": "weaver", "paths": []map[string]any{{"path": "a", "start_line": 9, "end_line": 3}}},
			"too many paths":      {"repository": "weaver", "paths": many},
			"wrong type":          {"repository": "weaver", "paths": "a.go"},
		} {
			if text, isErr := runTool(t, handleReadCode, args); !isErr {
				t.Errorf("%s: want an error result, got %s", name, text)
			}
		}
		if reqs := api.requests(); len(reqs) != 0 {
			t.Errorf("bad arguments made requests: %v", reqs)
		}
	})
}

// --- search_code ---

// searchMatch is a match as the API returns it with context.
func searchMatch(path string, line int, text string, before, after []string) map[string]any {
	return map[string]any{"path": path, "line": line, "text": text, "context_before": before, "context_after": after}
}

// serveCodeSearch answers a repository's search route with the matches
// byQuery holds for the request's q; truncated marks the queries the API cut.
func serveCodeSearch(api *fakeAPI, id string, byQuery map[string][]map[string]any, truncated map[string]bool) {
	api.on(codeRoute(id, "search"), func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		matches := byQuery[q]
		if matches == nil {
			matches = []map[string]any{}
		}
		writeAPIData(w, map[string]any{"ref": "main", "commit": codeCommit, "matches": matches, "truncated": truncated[q], "synced_at": codeSynced}, nil)
	})
}

func TestSearchCode_TwoQueriesOverTwoRepositoriesMergeOverlappingContext(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveCodeSearch(api, codeRepoWeaverID, map[string][]map[string]any{
		"Foo": {
			searchMatch("a.go", 10, "func Foo() {", []string{"ctx eight", "ctx nine"}, []string{"ctx eleven", "Bar() // twelve"}),
			searchMatch("a.go", 40, "Foo()", []string{"ctx thirty-eight", "ctx thirty-nine"}, []string{"ctx forty-one"}),
		},
		"Bar": {
			searchMatch("a.go", 12, "Bar() // twelve", []string{"func Foo() {", "ctx eleven"}, []string{"ctx thirteen", "ctx fourteen"}),
		},
	}, nil)
	serveCodeSearch(api, codeRepoLoomID, map[string][]map[string]any{
		"Foo": {searchMatch("b.go", 2, "Foo := 1", []string{"package b"}, []string{"", "ctx four"})},
	}, nil)

	text, isErr := runTool(t, handleSearchCode, map[string]any{"queries": []string{"Foo", "Bar"}, "repositories": []string{"weaver", "acme/loom"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	searches := append(api.sent(codeRoute(codeRepoWeaverID, "search")), api.sent(codeRoute(codeRepoLoomID, "search"))...)
	if len(searches) != 4 {
		t.Fatalf("made %d search requests, want 4", len(searches))
	}
	for _, c := range searches {
		if !strings.Contains(c.Query, "context=2") {
			t.Errorf("search request lacks context=2: %s", c.Query)
		}
	}
	wantA := "### a.go\n8-ctx eight\n9-ctx nine\n10:func Foo() {\n11-ctx eleven\n12:Bar() // twelve\n13-ctx thirteen\n14-ctx fourteen\n--\n38-ctx thirty-eight\n39-ctx thirty-nine\n40:Foo()\n41-ctx forty-one\n"
	wantB := "### b.go\n1-package b\n2:Foo := 1\n3-\n4-ctx four\n"
	for _, want := range []string{
		"N:text", wantA, wantB,
		"## acme/weaver · main (0123456) · Mirror last synced: " + codeSynced,
		`- "Foo": 2 matches in 1 file`, `- "Bar": 1 match in 1 file`, `- "Bar": no matches`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "ctx eleven") != 1 || strings.Count(text, "Bar() // twelve") != 1 {
		t.Errorf("a line shared by two matches must print once:\n%s", text)
	}
	if strings.Index(text, "## acme/weaver") > strings.Index(text, "## acme/loom") {
		t.Errorf("repositories must print in the order given:\n%s", text)
	}
}

func TestSearchCode_ProjectSearchesEveryRepository(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/repositories", []map[string]any{
		{"id": codeRepoWeaverID, "name": "weaver", "full_name": "acme/weaver"},
		{"id": codeRepoLoomID, "name": "loom"},
	})
	serveCodeSearch(api, codeRepoWeaverID, map[string][]map[string]any{"Foo": {searchMatch("a.go", 3, "Foo()", nil, nil)}}, nil)
	serveCodeSearch(api, codeRepoLoomID, map[string][]map[string]any{"Foo": {searchMatch("c.go", 7, "x := Foo()", nil, nil)}}, nil)

	text, isErr := runTool(t, handleSearchCode, map[string]any{"queries": []string{"Foo"}, "project": "TF", "context": 0, "path": "src", "ref": "dev", "regex": true, "ignore_case": true})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"## acme/weaver", "### a.go\n3:Foo()\n", "## loom", "### c.go\n7:x := Foo()\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	for _, c := range api.sent("GET /api/v1/repositories/") {
		if strings.Contains(c.Query, "context=") {
			t.Errorf("context 0 must not be sent: %s", c.Query)
		}
		for _, want := range []string{"path=src", "ref=dev", "regex=true", "ignore_case=true"} {
			if !strings.Contains(c.Query, want) {
				t.Errorf("search request lacks %s: %s", want, c.Query)
			}
		}
	}
	if strings.Contains(text, "N:text") {
		t.Errorf("without context the legend is noise:\n%s", text)
	}
}

func TestSearchCode_TruncationAndFailuresAreNamedPerQueryAndRepository(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	serveCodeSearch(api, codeRepoWeaverID, map[string][]map[string]any{"Foo": {searchMatch("a.go", 3, "Foo()", nil, nil)}}, map[string]bool{"Foo": true})
	api.on(codeRoute(codeRepoLoomID, "search"), func(w http.ResponseWriter, _ *http.Request) {
		writeKeyedError(w, http.StatusConflict, "mirror_not_ready", "the repository mirror is not ready yet")
	})
	text, isErr := runTool(t, handleSearchCode, map[string]any{"queries": []string{"Foo"}, "repositories": []string{"weaver", "loom", "nope"}})
	if isErr {
		t.Fatalf("one search succeeded: want a result, got an error: %s", text)
	}
	for _, want := range []string{
		`- "Foo": 1 match in 1 file; the API cut its matches short`,
		`- "Foo": FAILED: the repository mirror is not ready yet`,
		"FAILED nope: no repository",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}

	text, isErr = runTool(t, handleSearchCode, map[string]any{"queries": []string{"Foo"}, "repositories": []string{"loom"}})
	if !isErr || !strings.Contains(text, "not ready yet") {
		t.Errorf("every search failed: want an error result, got %v: %s", isErr, text)
	}
	text, isErr = runTool(t, handleSearchCode, map[string]any{"queries": []string{"Foo"}, "repositories": []string{"nope"}})
	if !isErr || !strings.Contains(text, "acme/weaver") {
		t.Errorf("no repository resolved: want an error with the candidates, got %v: %s", isErr, text)
	}
}

func TestSearchCode_ManyMatchesStayUnderTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	serveCodeRepos(api)
	long := strings.Repeat("y", 200)
	var matches []map[string]any
	for f := 0; f < 10; f++ {
		for m := 0; m < 20; m++ {
			line := 10 + m*30
			ctx := []string{long, long, long, long, long}
			matches = append(matches, searchMatch(fmt.Sprintf("dir/file%02d.go", f), line, "x "+long, ctx, ctx))
		}
	}
	serveCodeSearch(api, codeRepoWeaverID, map[string][]map[string]any{"x": matches}, map[string]bool{"x": true})
	serveCodeSearch(api, codeRepoLoomID, map[string][]map[string]any{"x": matches[:40]}, nil)

	text, isErr := runTool(t, handleSearchCode, map[string]any{"queries": []string{"x"}, "repositories": []string{"weaver", "loom"}, "context": 5})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	for _, want := range []string{"(context left out to fit)", "Left out", "files with matches not shown: dir/file", "acme/loom"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text[len(text)-1500:])
		}
	}
}

func TestSearchCode_BadArgumentsMakeNoRequest(t *testing.T) {
	api := newFakeAPI(t)
	many := make([]string, 201)
	for i := range many {
		many[i] = fmt.Sprintf("repo%d", i)
	}
	for name, args := range map[string]map[string]any{
		"no queries":     {"repositories": []string{"weaver"}},
		"an empty query": {"queries": []string{""}, "repositories": []string{"weaver"}},
		"context 6":      {"queries": []string{"x"}, "repositories": []string{"weaver"}, "context": 6},
		"both":           {"queries": []string{"x"}, "repositories": []string{"weaver"}, "project": "TF"},
		"neither":        {"queries": []string{"x"}},
		"too many pairs": {"queries": []string{"x"}, "repositories": many},
		"wrong type":     {"queries": "x", "repositories": []string{"weaver"}},
	} {
		if text, isErr := runTool(t, handleSearchCode, args); !isErr {
			t.Errorf("%s: want an error result, got %s", name, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("bad arguments made requests: %v", reqs)
	}
}

func TestSearchCode_ProjectErrors(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/repositories", []map[string]any{})
	if text, isErr := runTool(t, handleSearchCode, map[string]any{"queries": []string{"x"}, "project": "TF"}); !isErr || !strings.Contains(text, "no repositories") {
		t.Errorf("a project without repositories: want an error, got %v: %s", isErr, text)
	}
	if text, isErr := runTool(t, handleSearchCode, map[string]any{"queries": []string{"x"}, "project": "ZZ"}); !isErr || !strings.Contains(text, "no project ZZ") {
		t.Errorf("an unknown project: want an error, got %v: %s", isErr, text)
	}
}

func TestCodeAndMemoryTools_DefinitionsAreValidAndShort(t *testing.T) {
	for name, define := range map[string]func(string) mcp.Tool{
		"read_code": readCodeTool, "search_code": searchCodeTool, "get_symbols": getSymbolsTool, "find_symbols": findSymbolsTool, "find_references": findReferencesTool, "find_memories": findMemoriesTool,
	} {
		tool := define(setFull)
		raw, err := json.Marshal(tool)
		if err != nil {
			t.Fatalf("%s: the definition does not encode: %v", name, err)
		}
		if tool.Name != name {
			t.Errorf("defined as %q, want %q", tool.Name, name)
		}
		t.Logf("%s: %d bytes", name, len(raw))
		if len(raw) > 1600 {
			t.Errorf("%s: the definition is %d bytes; keep a tool near 600 to 1,500", name, len(raw))
		}
	}
}
