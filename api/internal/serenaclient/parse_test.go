package serenaclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// fixture reads one recorded answer from testdata/serena-2.1.0.
func fixture(t *testing.T, name string) (text string, isError bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtureDir, name+".json"))
	noErr(t, err)
	var f struct {
		Text    string `json:"text"`
		IsError bool   `json:"isError"`
	}
	noErr(t, json.Unmarshal(raw, &f))
	return f.Text, f.IsError
}

func equal(t *testing.T, want, got any, msg ...any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Errorf("%v\nwant %#v\ngot  %#v", fmt.Sprint(msg...), want, got)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func errorIs(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Errorf("error %v is not %v", err, target)
	}
}

func asErr[T error](t *testing.T, err error, target *T) {
	t.Helper()
	if !errors.As(err, target) {
		t.Fatalf("error %v is not a %T", err, *target)
	}
}

func length(t *testing.T, v any, n int, msg ...any) {
	t.Helper()
	if got := reflect.ValueOf(v).Len(); got != n {
		t.Fatalf("length %d, want %d: %#v", got, n, v)
	}
}

func isTrue(t *testing.T, ok bool, msg ...any) {
	t.Helper()
	if !ok {
		t.Fatalf("expected true: %v", msg)
	}
}

// isNilValue is true for nil and for a nil pointer, slice or map.
func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

func isNil(t *testing.T, v any, msg ...any) {
	t.Helper()
	if !isNilValue(v) {
		t.Errorf("expected nil, got %#v %v", v, msg)
	}
}

func notNil(t *testing.T, v any, msg ...any) {
	t.Helper()
	if isNilValue(v) {
		t.Fatalf("expected non-nil %v", msg)
	}
}

func empty(t *testing.T, v any) {
	t.Helper()
	if reflect.ValueOf(v).Len() != 0 {
		t.Errorf("expected empty, got %#v", v)
	}
}

func contains(t *testing.T, s, sub string) {
	t.Helper()
	if !strings.Contains(s, sub) {
		t.Errorf("%q does not contain %q", s, sub)
	}
}

func mustSymbols(t *testing.T, name string) []model.CodeSymbol {
	t.Helper()
	text, isErr := fixture(t, name)
	isTrue(t, !isErr)
	got, err := parseSymbols(text)
	noErr(t, err)
	return got
}

func mustReferences(t *testing.T, name string) []model.CodeSymbolReference {
	t.Helper()
	text, isErr := fixture(t, name)
	isTrue(t, !isErr)
	got, err := parseReferences(text)
	noErr(t, err)
	return got
}

func TestParseSymbols_GoOverview(t *testing.T) {
	got := mustSymbols(t, "go-overview")
	length(t, got, 8)

	equal(t, model.CodeSymbol{
		Name: "Shape", NamePath: "Shape", Kind: "Interface",
		Path: "pkg/shapes/shapes.go", StartLine: 7, EndLine: 9,
		Children: []model.CodeSymbol{
			{Name: "Area", NamePath: "Shape/Area", Kind: "Method", StartLine: 8, EndLine: 8},
		},
	}, got[0])
	equal(t, model.CodeSymbol{
		Name: "Area", NamePath: "Area[0]", Kind: "Method",
		Path: "pkg/shapes/shapes.go", StartLine: 17, EndLine: 19,
	}, got[2])
	isNil(t, got[2].Children)
	equal(t, model.CodeSymbol{
		Name: "DefaultCircle", NamePath: "DefaultCircle", Kind: "Variable",
		Path: "pkg/shapes/shapes.go", StartLine: 42, EndLine: 42,
	}, got[7])
	for _, s := range got {
		isNil(t, s.Body, s.NamePath)
	}
}

func TestParseSymbols_TypeScriptOverviewSortedByLine(t *testing.T) {
	got := mustSymbols(t, "typescript-overview")
	type span struct {
		namePath   string
		start, end int
	}
	var top []span
	for _, s := range got {
		top = append(top, span{s.NamePath, s.StartLine, s.EndLine})
	}
	equal(t, []span{
		{"Shape", 1, 3}, {"Circle", 5, 17}, {"total", 19, 20}, {"Unit", 22, 25}, {"Geometry", 27, 31},
	}, top)

	circle := got[1]
	var members []span
	for _, c := range circle.Children {
		members = append(members, span{c.NamePath, c.StartLine, c.EndLine})
	}
	equal(t, []span{
		{"Circle/constructor", 6, 6}, {"Circle/radius", 6, 6}, {"Circle/area", 8, 10},
		{"Circle/scale[0]", 12, 12}, {"Circle/scale[1]", 13, 13}, {"Circle/scale[2]", 14, 16},
	}, members)
	equal(t, "Constructor", circle.Children[0].Kind)
	equal(t, "Property", circle.Children[1].Kind)
	for _, c := range circle.Children[3:] {
		equal(t, "scale", c.Name)
		equal(t, "Method", c.Kind)
		empty(t, c.Path)
	}

	unit := got[3]
	length(t, unit.Children, 2)
	equal(t, "Metre", unit.Children[0].Name)
	equal(t, 23, unit.Children[0].StartLine)
	equal(t, "Foot", unit.Children[1].Name)
	equal(t, 24, unit.Children[1].StartLine)

	total := got[2]
	length(t, total.Children, 1)
	equal(t, "shapes.reduce() callback", total.Children[0].Name)
	equal(t, 20, total.Children[0].StartLine)
}

func TestParseSymbols_PythonOverview(t *testing.T) {
	got := mustSymbols(t, "python-overview")
	length(t, got, 4)

	equal(t, "UNIT", got[0].Name)
	equal(t, 5, got[0].StartLine)

	shape := got[1]
	equal(t, "Shape", shape.Name)
	equal(t, [2]int{8, 15}, [2]int{shape.StartLine, shape.EndLine})
	length(t, shape.Children, 2)
	equal(t, [3]any{"area", 11, 12}, [3]any{shape.Children[0].Name, shape.Children[0].StartLine, shape.Children[0].EndLine})
	equal(t, [4]any{"Meta", "Class", 14, 15}, [4]any{shape.Children[1].Name, shape.Children[1].Kind, shape.Children[1].StartLine, shape.Children[1].EndLine})

	circle := got[2]
	equal(t, [2]int{18, 27}, [2]int{circle.StartLine, circle.EndLine})
	length(t, circle.Children, 3)
	equal(t, [2]any{"radius", 20}, [2]any{circle.Children[0].Name, circle.Children[0].StartLine})
	equal(t, [2]any{"area", 22}, [2]any{circle.Children[1].Name, circle.Children[1].StartLine})
	equal(t, [3]any{"diameter", 25, 27}, [3]any{circle.Children[2].Name, circle.Children[2].StartLine, circle.Children[2].EndLine})

	total := got[3]
	equal(t, [2]int{30, 31}, [2]int{total.StartLine, total.EndLine})
	length(t, total.Children, 1)
	equal(t, [2]any{"shapes", 30}, [2]any{total.Children[0].Name, total.Children[0].StartLine})
}

func TestParseSymbols_EmptyFile(t *testing.T) {
	for _, name := range []string{"python-overview-empty", "go-find-none"} {
		got := mustSymbols(t, name)
		length(t, got, 0, name)
	}
}

func TestParseSymbols_Bodies(t *testing.T) {
	got := mustSymbols(t, "go-find-body")
	length(t, got, 1)
	notNil(t, got[0].Body)
	equal(t, "func Total(shapes ...Shape) float64 {\n\tsum := 0.0\n\tfor _, s := range shapes {\n\t\tsum += s.Area()\n\t}\n\treturn sum\n}", *got[0].Body)
	equal(t, [2]int{32, 38}, [2]int{got[0].StartLine, got[0].EndLine})

	ts := mustSymbols(t, "typescript-find-body-overloads")
	length(t, ts, 3)
	for i, want := range []string{"Circle/scale[0]", "Circle/scale[1]", "Circle/scale[2]"} {
		equal(t, want, ts[i].NamePath)
		equal(t, "scale", ts[i].Name)
		notNil(t, ts[i].Body)
	}
	equal(t, "scale(by: number): Circle", *ts[0].Body)
	equal(t, "src/shapes.ts", ts[0].Path)
}

func TestParseSymbols_TopLevelNameIsLastSegment(t *testing.T) {
	got := mustSymbols(t, "go-find-substring")
	length(t, got, 3)
	for _, s := range got {
		equal(t, "Area", s.Name, s.NamePath)
	}
	equal(t, "Shape/Area", got[0].NamePath)
	equal(t, "Area[0]", got[1].NamePath)
	equal(t, "Area[1]", got[2].NamePath)
}

func TestParseSymbols_Directory(t *testing.T) {
	got := mustSymbols(t, "go-overview-directory")
	length(t, got, 9)
	equal(t, "pkg", got[0].Name)
	equal(t, "Package", got[0].Kind)
	equal(t, [2]int{1, 1}, [2]int{got[0].StartLine, got[0].EndLine})
	equal(t, "pkg/shapes/shapes.go", got[1].Path)
}

func TestParseReferences_Go(t *testing.T) {
	got := mustReferences(t, "go-references")
	length(t, got, 3)

	equal(t, model.CodeSymbolReference{
		Path: "main.go", Line: 10, Text: "\tc := shapes.Circle{Radius: 2}",
		Before: []string{"func main() {"},
		After:  []string{"\tfmt.Println(shapes.Total(c, &shapes.Square{Side: 3}))"},
		Symbol: &model.CodeSymbol{Name: "main", NamePath: "main", Kind: "Function", StartLine: 9, EndLine: 13},
	}, got[0])

	equal(t, "pkg/shapes/shapes.go", got[1].Path)
	equal(t, 17, got[1].Line)
	equal(t, []string{"// Area returns the circle's area."}, got[1].Before)
	notNil(t, got[1].Symbol)
	equal(t, model.CodeSymbol{Name: "Area", NamePath: "Area[0]", Kind: "Method", StartLine: 17, EndLine: 19}, *got[1].Symbol)

	equal(t, 42, got[2].Line)
	equal(t, "var DefaultCircle = Circle{Radius: Unit}", got[2].Text)
	equal(t, []string{""}, got[2].Before)
	equal(t, []string{""}, got[2].After)
}

func TestParseReferences_FileLevelHasNoSymbol(t *testing.T) {
	got := mustReferences(t, "typescript-references-file-level")
	length(t, got, 2)

	equal(t, "src/main.ts", got[0].Path)
	equal(t, 1, got[0].Line)
	equal(t, "import { Circle, total } from './shapes'", got[0].Text)
	notNil(t, got[0].Before)
	empty(t, got[0].Before)
	equal(t, []string{""}, got[0].After)
	isNil(t, got[0].Symbol)

	equal(t, 4, got[1].Line)
	equal(t, "console.log(total([c]), c.area(), c.scale(2))", got[1].Text)
	equal(t, []string{"const c = new Circle(2)"}, got[1].Before)
	equal(t, []string{""}, got[1].After)
	isNil(t, got[1].Symbol)
}

func TestParseReferences_SortedByPathThenLine(t *testing.T) {
	got := mustReferences(t, "typescript-references-method")
	length(t, got, 3)
	var order [][2]any
	for _, r := range got {
		order = append(order, [2]any{r.Path, r.Line})
	}
	equal(t, [][2]any{{"src/main.ts", 4}, {"src/shapes.ts", 2}, {"src/shapes.ts", 20}}, order)
}

func TestParseReferences_SameLineOrderedBySymbol(t *testing.T) {
	// Three references on one line, in three kinds' lists (a JSON object, so Go
	// reads them in map order): the order must not depend on that.
	const snippet = "  >   3: x := f(g())"
	text := `{"a.go": {
		"Method":   [{"name_path": "b/c", "body_location": {"start_line": 0, "end_line": 4}, "content_around_reference": "` + snippet + `"}],
		"Function": [{"name_path": "a", "body_location": {"start_line": 0, "end_line": 4}, "content_around_reference": "` + snippet + `"}],
		"File":     [{"content_around_reference": "` + snippet + `"}]
	}}`
	for range 30 {
		got, err := parseReferences(text)
		noErr(t, err)
		length(t, got, 3)
		var order []string
		for _, r := range got {
			order = append(order, symbolNamePath(r.Symbol))
		}
		equal(t, []string{"", "a", "b/c"}, order)
	}
}

func TestParseReferences_SnippetText(t *testing.T) {
	// A context line may be empty or hold a colon; the reference line's text
	// keeps everything after "<n>:".
	text := `{"a.go": {"Function": [{"name_path": "f", "body_location": {"start_line": 0, "end_line": 4},
		"content_around_reference": "...   1:\n  >   2:\tx := m[\"k:v\"]  // a: b\n...   3:"}]}}`
	got, err := parseReferences(text)
	noErr(t, err)
	length(t, got, 1)
	equal(t, 3, got[0].Line)
	equal(t, "\tx := m[\"k:v\"]  // a: b", got[0].Text)
	equal(t, []string{""}, got[0].Before)
	equal(t, []string{""}, got[0].After)
}

func TestParse_TooLong(t *testing.T) {
	text, _ := fixture(t, "go-find-too-long")
	_, err := parseSymbols(text)
	errorIs(t, err, ErrTooLarge)

	text, _ = fixture(t, "go-references-too-long")
	_, err = parseReferences(text)
	errorIs(t, err, ErrTooLarge)
}

func TestParse_BadAnswers(t *testing.T) {
	sym := func(body string) string {
		return `[{"name_path": "a", "kind": "Function", "relative_path": "a.go"` + body + `}]`
	}
	ref := func(entry string) string {
		return `{"a.go": {"Function": [` + entry + `]}}`
	}
	loc := `, "body_location": {"start_line": 1, "end_line": 2}`
	for name, tc := range map[string]struct {
		parse func(string) error
		text  string
	}{
		"not json":                     {symErr, "hello"},
		"symbols then text":            {symErr, "[] hello"},
		"references then text":         {refErr, "{} hello"},
		"object for symbols":           {symErr, "{}"},
		"no body_location":             {symErr, sym("")},
		"null start_line":              {symErr, sym(`, "body_location": {"start_line": null, "end_line": 2}`)},
		"missing end_line":             {symErr, sym(`, "body_location": {"start_line": 1}`)},
		"null body_location":           {symErr, sym(`, "body_location": null`)},
		"no name_path":                 {symErr, `[{"kind": "Function", "relative_path": "a.go"` + loc + `}]`},
		"no kind":                      {symErr, `[{"name_path": "a", "relative_path": "a.go"` + loc + `}]`},
		"no relative_path":             {symErr, `[{"name_path": "a", "kind": "Function"` + loc + `}]`},
		"member without name":          {symErr, sym(loc + `, "children": {"Method": [{"body_location": {"start_line": 1, "end_line": 2}}]}`)},
		"member without body_location": {symErr, sym(loc + `, "children": {"Method": [{"name": "m"}]}`)},
		"array for references":         {refErr, "[]"},
		"references not json":          {refErr, "hello"},
		"snippet without >":            {refErr, ref(`{"name_path": "f", "body_location": {"start_line": 0, "end_line": 1}, "content_around_reference": "...   1:x\n...   2:y"}`)},
		"snippet with two >":           {refErr, ref(`{"name_path": "f", "body_location": {"start_line": 0, "end_line": 1}, "content_around_reference": "  >   1:x\n  >   2:y"}`)},
		"snippet with a stray line":    {refErr, ref(`{"name_path": "f", "body_location": {"start_line": 0, "end_line": 1}, "content_around_reference": "  >   1:x\nstray"}`)},
		"reference without name_path":  {refErr, ref(`{"body_location": {"start_line": 0, "end_line": 1}, "content_around_reference": "  >   1:x"}`)},
		"reference without location":   {refErr, ref(`{"name_path": "f", "content_around_reference": "  >   1:x"}`)},
		"reference without snippet":    {refErr, ref(`{"name_path": "f", "body_location": {"start_line": 0, "end_line": 1}}`)},
	} {
		t.Run(name, func(t *testing.T) {
			errorIs(t, tc.parse(tc.text), ErrBadAnswer)
		})
	}
}

func symErr(text string) error {
	_, err := parseSymbols(text)
	return err
}

func refErr(text string) error {
	_, err := parseReferences(text)
	return err
}

func TestParseReferences_FileKindNeedsNoLocation(t *testing.T) {
	text := `{"a.go": {"File": [{"content_around_reference": "  >   0:import x"}]}}`
	got, err := parseReferences(text)
	noErr(t, err)
	length(t, got, 1)
	equal(t, 1, got[0].Line)
	isNil(t, got[0].Symbol)
}

func TestClassifyToolError(t *testing.T) {
	id := uuid.MustParse("6f1b8f0e-7a64-4d59-9c0e-3a1d6c1f2b11")

	errText := func(name string) string {
		text, isErr := fixture(t, name)
		isTrue(t, isErr, name)
		return text
	}

	errorIs(t, classifyToolError(errText("go-find-missing-path"), id), ErrPathNotFound)
	errorIs(t, classifyToolError(errText("go-references-not-found"), id), ErrSymbolNotFound)

	var amb *AmbiguousError
	err := classifyToolError(errText("go-references-ambiguous"), id)
	asErr(t, err, &amb)
	errorIs(t, err, ErrAmbiguous)
	equal(t, []string{"Shape/Area", "Area[0]", "Area[1]"}, amb.Candidates)

	err = classifyToolError(errText("python-references-ambiguous"), id)
	asErr(t, err, &amb)
	equal(t, []string{"Shape/area", "Circle/area"}, amb.Candidates)

	errorIs(t, classifyToolError(errText("go-find-unsupported-file"), id), ErrFileUnsupported)
	errorIs(t, classifyToolError(
		"Error executing tool get_symbols_overview: ValueError: Cannot extract symbols from file go.mod. Active language servers: ['go']", id),
		ErrFileUnsupported)

	var qe *QueryError
	err = classifyToolError(errText("go-find-outside-root"), id)
	asErr(t, err, &qe)
	errorIs(t, err, ErrQuery)
	contains(t, qe.Text, "ValueError: relative_path=")

	root := "/var/lib/serena/checkouts/" + id.String()
	err = classifyToolError("Error executing tool find_symbol: OSError: bad "+root+"/a.go in ("+root+")", id)
	asErr(t, err, &qe)
	equal(t, "OSError: bad a.go in (.)", qe.Text)
}

func TestClassifyToolError_OtherRepositoryPathIsKept(t *testing.T) {
	id := uuid.MustParse("6f1b8f0e-7a64-4d59-9c0e-3a1d6c1f2b11")
	other := "/var/lib/serena/checkouts/0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	var qe *QueryError
	err := classifyToolError("Error executing tool find_symbol: OSError: bad "+other+"/a.go in ("+other+")", id)
	asErr(t, err, &qe)
	equal(t, "OSError: bad "+other+"/a.go in ("+other+")", qe.Text)
}

func TestClassifyToolError_KeepsWhatIsGluedToThePath(t *testing.T) {
	id := uuid.MustParse("6f1b8f0e-7a64-4d59-9c0e-3a1d6c1f2b11")
	root := "/var/lib/serena/checkouts/" + id.String()
	var qe *QueryError
	err := classifyToolError("Error executing tool find_symbol: OSError: path="+root+"/a.go root="+root, id)
	asErr(t, err, &qe)
	equal(t, "OSError: path=a.go root=.", qe.Text)
}

func TestClassifyToolError_AmbiguousWithoutAList(t *testing.T) {
	var amb *AmbiguousError
	err := classifyToolError("Error executing tool find_referencing_symbols: ValueError: Found multiple 2 symbols matching 'x'. They are: not json", uuid.New())
	asErr(t, err, &amb)
	isNil(t, amb.Candidates)
}

func TestClassifyToolError_NoPrefix(t *testing.T) {
	var qe *QueryError
	err := classifyToolError("something odd", uuid.New())
	asErr(t, err, &qe)
	equal(t, "something odd", qe.Text)
}

func TestErrorTypes(t *testing.T) {
	nr := &NotReadyError{State: "starting"}
	isTrue(t, errors.Is(nr, ErrNotReady), "NotReadyError is ErrNotReady")
	isTrue(t, !errors.Is(nr, ErrBusy), "NotReadyError is not ErrBusy")
	contains(t, nr.Error(), "starting")
	equal(t, ErrNotReady.Error(), (&NotReadyError{}).Error())

	contains(t, (&AmbiguousError{Candidates: []string{"a", "b"}}).Error(), "a, b")
	equal(t, ErrAmbiguous.Error(), (&AmbiguousError{}).Error())
	contains(t, (&QueryError{Text: "boom"}).Error(), "boom")
}
