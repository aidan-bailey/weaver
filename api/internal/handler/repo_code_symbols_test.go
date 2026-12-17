package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestRepoCodeHandler_Symbols(t *testing.T) {
	id := uuid.New()
	info := &model.AuthInfo{UserID: uuid.New()}
	f := &fakeRepoCode{at: repoCodeAt(), overview: &model.CodeSymbolOverview{
		Path: "pkg/shapes/shapes.go", Truncated: true,
		Symbols: []model.CodeSymbol{
			{
				Name: "Shape", NamePath: "Shape", Kind: "Interface", StartLine: 7, EndLine: 9,
				Path: "pkg/shapes/shapes.go", // a stray path never reaches the overview's JSON
				Children: []model.CodeSymbol{
					{Name: "Area", NamePath: "Shape/Area", Kind: "Method", StartLine: 8, EndLine: 8, Path: "x.go"},
				},
			},
			// A cap can leave an empty, non-nil Children: still no key.
			{Name: "Total", NamePath: "Total", Kind: "Function", StartLine: 12, EndLine: 14, Children: []model.CodeSymbol{}},
		},
	}}
	w := serveRepoCode(f, info, repoCodeURL(id, "symbols")+"?path=pkg/shapes/shapes.go")
	data := repoCodeData(t, w)

	if len(data) != 6 || data["ref"] != "main" || data["commit"] != "abc123" ||
		data["synced_at"] != "2026-12-03T07:30:00Z" || data["path"] != "pkg/shapes/shapes.go" || data["truncated"] != true {
		t.Errorf("data = %v", data)
	}
	syms := data["symbols"].([]any)
	if len(syms) != 2 {
		t.Fatalf("symbols = %v", syms)
	}
	s0, s1 := syms[0].(map[string]any), syms[1].(map[string]any)
	for _, k := range []string{"path", "body"} {
		if _, ok := s0[k]; ok {
			t.Errorf("symbol has a %q key: %v", k, s0)
		}
	}
	if s0["name"] != "Shape" || s0["name_path"] != "Shape" || s0["kind"] != "Interface" ||
		s0["start_line"] != float64(7) || s0["end_line"] != float64(9) {
		t.Errorf("symbol 0 = %v", s0)
	}
	kids := s0["children"].([]any)
	child := kids[0].(map[string]any)
	if len(kids) != 1 || len(child) != 5 || child["name"] != "Area" || child["name_path"] != "Shape/Area" ||
		child["kind"] != "Method" || child["start_line"] != float64(8) || child["end_line"] != float64(8) {
		t.Errorf("children = %v", kids)
	}
	if _, ok := s1["children"]; ok {
		t.Errorf("symbol without members has a children key: %v", s1)
	}
	if f.repo != id || f.info != info || f.path != "pkg/shapes/shapes.go" {
		t.Errorf("service got repo=%v info=%v path=%q", f.repo, f.info, f.path)
	}
}

func TestRepoCodeHandler_Symbols_EmptyIsArray(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), overview: &model.CodeSymbolOverview{Path: "a.go"}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "symbols")+"?path=a.go")
	data := repoCodeData(t, w)
	if s, ok := data["symbols"].([]any); !ok || len(s) != 0 {
		t.Errorf("symbols = %#v, want []", data["symbols"])
	}
}

func TestRepoCodeHandler_FindSymbols(t *testing.T) {
	id := uuid.New()
	f := &fakeRepoCode{at: repoCodeAt(), matches: &model.CodeSymbolMatches{
		Truncated: true,
		Symbols: []model.CodeSymbol{
			{Name: "Total", NamePath: "Total", Kind: "Function", Path: "pkg/shapes/shapes.go", StartLine: 32, EndLine: 38, Body: strPtr("func Total() {}")},
			{Name: "Total", NamePath: "Total", Kind: "Function", Path: "pkg/other.go", StartLine: 3, EndLine: 4},
		},
	}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(id, "symbols/find")+"?name=Total&path=pkg&body=1&substring=true")
	data := repoCodeData(t, w)

	if want := (model.CodeSymbolQuery{Name: "Total", Path: "pkg", Body: true, Substring: true}); f.symbolQ != want || f.repo != id {
		t.Errorf("service got %+v for repo %v, want %+v", f.symbolQ, f.repo, want)
	}
	if len(data) != 5 || data["ref"] != "main" || data["commit"] != "abc123" ||
		data["synced_at"] != "2026-12-03T07:30:00Z" || data["truncated"] != true {
		t.Errorf("data = %v", data)
	}
	syms := data["symbols"].([]any)
	s0, s1 := syms[0].(map[string]any), syms[1].(map[string]any)
	if s0["path"] != "pkg/shapes/shapes.go" || s0["body"] != "func Total() {}" || s0["start_line"] != float64(32) || s0["end_line"] != float64(38) {
		t.Errorf("symbol 0 = %v", s0)
	}
	if s1["path"] != "pkg/other.go" {
		t.Errorf("symbol 1 = %v", s1)
	}
	if _, ok := s1["body"]; ok {
		t.Errorf("symbol without a body has a body key: %v", s1)
	}
}

func TestRepoCodeHandler_FindSymbols_NoMatchesIsArray(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), matches: &model.CodeSymbolMatches{}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "symbols/find")+"?name=Nope&body=false&substring=0")
	data := repoCodeData(t, w)
	if !strings.Contains(w.Body.String(), `"symbols":[]`) {
		t.Errorf("body lacks an empty symbols array: %s", w.Body)
	}
	if s, ok := data["symbols"].([]any); !ok || len(s) != 0 {
		t.Errorf("symbols = %#v, want []", data["symbols"])
	}
	if want := (model.CodeSymbolQuery{Name: "Nope"}); f.symbolQ != want {
		t.Errorf("service got %+v, want %+v", f.symbolQ, want)
	}
}

func TestRepoCodeHandler_SymbolReferences(t *testing.T) {
	id := uuid.New()
	f := &fakeRepoCode{at: repoCodeAt(), references: &model.CodeSymbolReferences{
		Truncated: true,
		References: []model.CodeSymbolReference{
			{
				Path: "main.go", Line: 11, Text: "\tfmt.Println(shapes.Total())",
				Before: []string{"\tc := shapes.Circle{}"}, After: []string{"\tfmt.Println(c.Area())"},
				Symbol: &model.CodeSymbol{Name: "main", NamePath: "main", Kind: "Function", StartLine: 10, EndLine: 14},
			},
			{Path: "x.go", Line: 1, Text: "import shapes"}, // outside any symbol, nil context
		},
	}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(id, "symbols/references")+"?name=Total&path=pkg/shapes/shapes.go")
	data := repoCodeData(t, w)

	if f.repo != id || f.symbolName != "Total" || f.path != "pkg/shapes/shapes.go" {
		t.Errorf("service got repo=%v name=%q path=%q", f.repo, f.symbolName, f.path)
	}
	if len(data) != 5 || data["ref"] != "main" || data["commit"] != "abc123" ||
		data["synced_at"] != "2026-12-03T07:30:00Z" || data["truncated"] != true {
		t.Errorf("data = %v", data)
	}
	refs := data["references"].([]any)
	r0, r1 := refs[0].(map[string]any), refs[1].(map[string]any)
	if len(r0) != 6 || r0["path"] != "main.go" || r0["line"] != float64(11) || r0["text"] != "\tfmt.Println(shapes.Total())" {
		t.Errorf("reference 0 = %v", r0)
	}
	if before := r0["context_before"].([]any); len(before) != 1 || before[0] != "\tc := shapes.Circle{}" {
		t.Errorf("context_before = %v", before)
	}
	sym := r0["symbol"].(map[string]any)
	if len(sym) != 4 || sym["name_path"] != "main" || sym["kind"] != "Function" ||
		sym["start_line"] != float64(10) || sym["end_line"] != float64(14) {
		t.Errorf("symbol = %v", sym)
	}
	if _, ok := r1["symbol"]; ok {
		t.Errorf("reference outside any symbol has a symbol key: %v", r1)
	}
	for _, k := range []string{"context_before", "context_after"} {
		if v, ok := r1[k].([]any); !ok || len(v) != 0 {
			t.Errorf("reference 1 %s = %#v, want []", k, r1[k])
		}
	}
	if !strings.Contains(w.Body.String(), `"context_before":[]`) {
		t.Errorf("body lacks an empty context_before array: %s", w.Body)
	}
}

func TestRepoCodeHandler_SymbolReferences_NoneIsArray(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), references: &model.CodeSymbolReferences{}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "symbols/references")+"?name=A&path=a.go")
	data := repoCodeData(t, w)
	if s, ok := data["references"].([]any); !ok || len(s) != 0 {
		t.Errorf("references = %#v, want []", data["references"])
	}
}

func TestRepoCodeHandler_SymbolsBadParams(t *testing.T) {
	id := uuid.New()
	tests := []struct {
		name    string
		target  string
		wantKey string
	}{
		{"symbols without path", repoCodeURL(id, "symbols"), "invalid_path"},
		{"find without name", repoCodeURL(id, "symbols/find"), "invalid_symbol_name"},
		{"find with an empty name", repoCodeURL(id, "symbols/find") + "?name=", "invalid_symbol_name"},
		{"find with a name of 513 bytes", repoCodeURL(id, "symbols/find") + "?name=" + strings.Repeat("a", 513), "invalid_symbol_name"},
		{"find with a newline in the name", repoCodeURL(id, "symbols/find") + "?name=a%0Ab", "invalid_symbol_name"},
		{"find with a NUL in the name", repoCodeURL(id, "symbols/find") + "?name=a%00b", "invalid_symbol_name"},
		{"find with a DEL in the name", repoCodeURL(id, "symbols/find") + "?name=a%7Fb", "invalid_symbol_name"},
		{"find with invalid UTF-8 in the name", repoCodeURL(id, "symbols/find") + "?name=%FF", "invalid_symbol_name"},
		{"references with a DEL in the name", repoCodeURL(id, "symbols/references") + "?path=a.go&name=a%7Fb", "invalid_symbol_name"},
		{"references with invalid UTF-8 in the name", repoCodeURL(id, "symbols/references") + "?path=a.go&name=a%C3", "invalid_symbol_name"},
		{"references without path", repoCodeURL(id, "symbols/references") + "?name=A", "invalid_path"},
		{"references without name", repoCodeURL(id, "symbols/references") + "?path=a.go", "invalid_symbol_name"},
		{"references with a newline in the name", repoCodeURL(id, "symbols/references") + "?path=a.go&name=a%0Db", "invalid_symbol_name"},
		{"malformed uuid symbols", "/api/v1/repositories/not-a-uuid/symbols?path=a", ""},
		{"malformed uuid find", "/api/v1/repositories/not-a-uuid/symbols/find?name=a", ""},
		{"malformed uuid references", "/api/v1/repositories/not-a-uuid/symbols/references?name=a&path=a", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRepoCode{}
			w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, tt.target)
			want := http.StatusBadRequest
			if tt.wantKey == "" {
				want = http.StatusNotFound
			}
			if w.Code != want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, want, w.Body)
			}
			if got := errorKeyOf(t, w); got != tt.wantKey {
				t.Errorf("error_key = %q, want %q", got, tt.wantKey)
			}
			if f.calls != 0 {
				t.Errorf("service called %d times", f.calls)
			}
		})
	}
}

func TestRepoCodeHandler_SymbolsNameAtTheLimit(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), matches: &model.CodeSymbolMatches{}}
	name := strings.Repeat("é", 256) // 512 bytes
	serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "symbols/find")+"?name="+url.QueryEscape(name))
	if f.calls != 1 || f.symbolQ.Name != name {
		t.Errorf("calls = %d, name length %d, want a 512-byte name to pass", f.calls, len(f.symbolQ.Name))
	}
}

func TestRepoCodeHandler_SymbolsNameWithValidNonASCII(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), matches: &model.CodeSymbolMatches{}}
	const name = "合計_Σ"
	serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "symbols/find")+"?name="+url.QueryEscape(name))
	if f.calls != 1 || f.symbolQ.Name != name {
		t.Errorf("calls = %d, name %q, want a valid non-ASCII name to pass", f.calls, f.symbolQ.Name)
	}
}

func TestRepoCodeHandler_SymbolsNoAuthInfo(t *testing.T) {
	for _, route := range []string{"symbols?path=a", "symbols/find?name=a", "symbols/references?name=a&path=a"} {
		f := &fakeRepoCode{}
		w := serveRepoCode(f, nil, repoCodeURL(uuid.New(), route))
		if w.Code != http.StatusUnauthorized || f.calls != 0 {
			t.Errorf("%s: status = %d, calls = %d", route, w.Code, f.calls)
		}
	}
}

// The service's keyed errors go through the real handleRepoCodeError: status,
// key, params and Retry-After.
func TestRepoCodeHandler_SymbolsStatusCodes(t *testing.T) {
	keyed := func(sentinel error, key string, params map[string]string) error {
		return model.NewKeyedError(sentinel, key, "english message", params)
	}
	tests := []struct {
		name       string
		err        error
		status     int
		wantKey    string
		retryAfter string
		params     map[string]string
	}{
		{"unavailable", keyed(model.ErrUnavailable, "code_intelligence_unavailable", nil), 503, "code_intelligence_unavailable", "", nil},
		{"busy", keyed(model.ErrUnavailable, "code_intelligence_busy", nil), 503, "code_intelligence_busy", "10", nil},
		{"warming", keyed(model.ErrUnavailable, "code_intelligence_warming", nil), 503, "code_intelligence_warming", "30", nil},
		{"not ready", keyed(model.ErrConflict, "code_intelligence_not_ready", map[string]string{"state": "starting"}), 409, "code_intelligence_not_ready", "30", map[string]string{"state": "starting"}},
		{"off", keyed(model.ErrConflict, "code_intelligence_off", nil), 409, "code_intelligence_off", "", nil},
		{"unsupported", keyed(model.ErrConflict, "code_intelligence_unsupported", nil), 409, "code_intelligence_unsupported", "", nil},
		{"path not found", keyed(model.ErrNotFound, "path_not_found", nil), 404, "path_not_found", "", nil},
		{"symbol not found", keyed(model.ErrNotFound, "symbol_not_found", nil), 404, "symbol_not_found", "", nil},
		{"path not a file", keyed(model.ErrValidation, "path_not_a_file", nil), 400, "path_not_a_file", "", nil},
		{"symbol ambiguous", keyed(model.ErrConflict, "symbol_ambiguous", map[string]string{"candidates": "A, B"}), 409, "symbol_ambiguous", "", map[string]string{"candidates": "A, B"}},
		{"file unsupported", keyed(model.ErrValidation, "symbol_file_unsupported", nil), 400, "symbol_file_unsupported", "", nil},
		{"answer too large", keyed(model.ErrValidation, "symbol_answer_too_large", nil), 400, "symbol_answer_too_large", "", nil},
		{"query failed", keyed(model.ErrValidation, "symbol_query_failed", nil), 400, "symbol_query_failed", "", nil},
		{"mirror busy", keyed(model.ErrUnavailable, "mirror_busy", nil), 503, "mirror_busy", "10", nil},
		{"bare not found", model.ErrNotFound, 404, "", "", nil},
		{"plain error", errors.New("serena exploded at /var/secret"), 500, "", "", nil},
	}
	routes := []string{"symbols?path=a.go", "symbols/find?name=A", "symbols/references?name=A&path=a.go"}
	for _, tt := range tests {
		for _, route := range routes {
			t.Run(tt.name+"/"+route, func(t *testing.T) {
				f := &fakeRepoCode{err: tt.err}
				w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), route))
				if w.Code != tt.status {
					t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.status, w.Body)
				}
				var resp struct {
					Error struct {
						Key     string            `json:"error_key"`
						Message string            `json:"message"`
						Params  map[string]string `json:"params"`
					} `json:"error"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
					t.Fatalf("decoding %s: %v", w.Body, err)
				}
				if resp.Error.Key != tt.wantKey {
					t.Errorf("error_key = %q, want %q", resp.Error.Key, tt.wantKey)
				}
				if got := w.Header().Get("Retry-After"); got != tt.retryAfter {
					t.Errorf("Retry-After = %q, want %q", got, tt.retryAfter)
				}
				if len(resp.Error.Params) != len(tt.params) {
					t.Errorf("params = %v, want %v", resp.Error.Params, tt.params)
				}
				for k, v := range tt.params {
					if resp.Error.Params[k] != v {
						t.Errorf("params[%s] = %q, want %q", k, resp.Error.Params[k], v)
					}
				}
				switch tt.name {
				case "bare not found":
					if resp.Error.Message != "repository not found" {
						t.Errorf("message = %q, want %q", resp.Error.Message, "repository not found")
					}
				case "plain error":
					if strings.Contains(w.Body.String(), "secret") {
						t.Errorf("body leaks internals: %s", w.Body)
					}
				}
			})
		}
	}
}

// A name path holds "/" and "[", and a caller sends them percent-encoded:
// the service must get them decoded.
func TestRepoCodeHandler_SymbolNameEncoding(t *testing.T) {
	for _, tt := range []struct{ query, want string }{
		{"Circle%2Farea", "Circle/area"},
		{"%2FCircle", "/Circle"},
		{"Area%5B1%5D", "Area[1]"},
		{"Circle/area", "Circle/area"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			f := &fakeRepoCode{at: repoCodeAt(), matches: &model.CodeSymbolMatches{}, references: &model.CodeSymbolReferences{}}
			repoCodeData(t, serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "symbols/find")+"?name="+tt.query))
			if f.symbolQ.Name != tt.want {
				t.Errorf("find got name %q, want %q", f.symbolQ.Name, tt.want)
			}
			repoCodeData(t, serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "symbols/references")+"?path=a.go&name="+tt.query))
			if f.symbolName != tt.want {
				t.Errorf("references got name %q, want %q", f.symbolName, tt.want)
			}
		})
	}
}
