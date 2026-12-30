package codegraph

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

const sampleDir = "testdata/sample"

func sampleJSON(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/sample.graph.json")
	if err != nil {
		t.Fatalf("reading the sample graph: %v", err)
	}
	return data
}

// sampleFiles lists the sample's code files, as an export would.
func sampleFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(os.DirFS(sampleDir), ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && IsCode(path) {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatalf("listing the sample: %v", err)
	}
	return files
}

func readSample(t *testing.T, data []byte) *Graph {
	t.Helper()
	g, err := FromGraphify(bytes.NewReader(data), os.DirFS(sampleDir), sampleFiles(t))
	if err != nil {
		t.Fatalf("FromGraphify() error = %v", err)
	}
	return g
}

// printed writes each link as "from -relation> to", with ~ for a guess.
func printed(g *Graph) []string {
	out := make([]string, 0, len(g.Links))
	for _, l := range g.Links {
		mark := " -"
		if l.Guess {
			mark = " ~"
		}
		out = append(out, g.Nodes[l.From].Name+mark+l.Relation+"> "+g.Nodes[l.To].Name)
	}
	return out
}

func named(t *testing.T, g *Graph, name string) Node {
	t.Helper()
	var found []Node
	for _, n := range g.Nodes {
		if n.Name == name {
			found = append(found, n)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d nodes are named %q, want 1", len(found), name)
	}
	return found[0]
}

func TestFromGraphify_Sample(t *testing.T) {
	g := readSample(t, sampleJSON(t))

	kinds := map[string]int{}
	for _, n := range g.Nodes {
		kinds[n.Kind.String()]++
	}
	if want := map[string]int{"file": 9, "function": 21, "definition": 13}; !maps.Equal(kinds, want) || len(g.Nodes) != 43 {
		t.Errorf("%d nodes of kinds %v, want 43 of %v", len(g.Nodes), kinds, want)
	}
	relations, guesses := map[string]int{}, 0
	for _, l := range g.Links {
		relations[l.Relation]++
		if l.Guess {
			guesses++
		}
	}
	want := map[string]int{
		"contains": 23, "references": 14, "calls": 11, "method": 11, "dispatches_to": 2,
		"imports": 2, "implemented_by": 1, "imports_from": 1, "indexes": 1,
	}
	if !maps.Equal(relations, want) || len(g.Links) != 66 || guesses != 7 {
		t.Errorf("%d links, %d guesses, by relation %v; want 66, 7, %v", len(g.Links), guesses, relations, want)
	}
	if got := g.FilesRead(); got != 9 {
		t.Errorf("FilesRead() = %d, want 9", got)
	}
	if !slices.IsSortedFunc(g.Nodes, func(a, b Node) int { return strings.Compare(a.ID, b.ID) }) {
		t.Error("the nodes are not in ID order")
	}
	if !slices.IsSortedFunc(g.Links, func(a, b Link) int {
		if a.From != b.From {
			return a.From - b.From
		}
		return a.To - b.To
	}) {
		t.Error("the links are not ordered by From, then To")
	}
	links := printed(g)

	t.Run("a Go file's imports are dropped, another's stay", func(t *testing.T) {
		var ofMain []string
		for _, l := range g.Links {
			from, to := g.Nodes[l.From], g.Nodes[l.To]
			if (from.Kind == KindFile && from.Path == "cmd/shop/main.go") || (to.Kind == KindFile && to.Path == "cmd/shop/main.go") {
				ofMain = append(ofMain, from.Name+" -"+l.Relation+"> "+to.Name)
			}
		}
		if want := []string{"main.go -contains> main()"}; !slices.Equal(ofMain, want) {
			t.Errorf("links of cmd/shop/main.go = %v, want %v", ofMain, want)
		}
		if !slices.Contains(links, "OrdersPage.tsx -imports_from> orders.ts") {
			t.Errorf("the page's import of orders.ts is gone: %v", links)
		}
	})

	t.Run("outside names are dropped", func(t *testing.T) {
		for _, n := range g.Nodes {
			if n.Name == "context.Context" || n.Path == "" {
				t.Errorf("an outside name is a node: %+v", n)
			}
		}
	})

	t.Run("a method carries its type", func(t *testing.T) {
		for _, name := range []string{"OrderService.Place()", "OrderStore.LoadOrder()", "EmailSender.Send()"} {
			if got := named(t, g, name).Kind; got != KindFunction {
				t.Errorf("%s is a %v", name, got)
			}
		}
	})

	t.Run("an interface of one method that fits more than three types links to none", func(t *testing.T) {
		for _, l := range links {
			if strings.HasPrefix(l, "Sender.Send() ~dispatches_to>") {
				t.Errorf("still there: %s", l)
			}
		}
		if !slices.Contains(links, "OrderStore.LoadOrder() ~dispatches_to> OrderRepository.LoadOrder()") {
			t.Errorf("the interface of two methods lost its link: %v", links)
		}
		var implemented []string
		for _, l := range links {
			if strings.Contains(l, "implemented_by") {
				implemented = append(implemented, l)
			}
		}
		if want := []string{"OrderStore ~implemented_by> OrderRepository"}; !slices.Equal(implemented, want) {
			t.Errorf("implemented_by links = %v, want %v", implemented, want)
		}
	})

	t.Run("a configuration key is no node", func(t *testing.T) {
		var graph map[string]any
		if err := json.Unmarshal(sampleJSON(t), &graph); err != nil {
			t.Fatal(err)
		}
		graph["nodes"] = append(graph["nodes"].([]any), node("web_package_react", "react", "web/package.json", "L1"))
		graph["links"] = append(graph["links"].([]any), link("web_src_api_orders", "imports", "web_package_react"))
		data, err := json.Marshal(graph)
		if err != nil {
			t.Fatal(err)
		}
		if got := readSample(t, data); !reflect.DeepEqual(got, g) {
			t.Errorf("a node of web/package.json changed the graph: %d nodes, %d links", len(got.Nodes), len(got.Links))
		}
	})

	t.Run("places and comments", func(t *testing.T) {
		place := named(t, g, "OrderService.Place()")
		if got := place.Where(); got != "internal/service/orders.go:30" {
			t.Errorf("Where() = %q", got)
		}
		comments := map[string]string{
			"OrderService.Place()": "Place prices an order, saves it and tells the customer. A discount applies from the hundredth order on.",
			"daily_report()":       "Counts the orders of one day.",
			"orders":               "Every order a customer placed.",
			"EmailSender.Send()":   "",
			"orders_by_price":      "",
		}
		for name, want := range comments {
			if got := named(t, g, name).Comment; got != want {
				t.Errorf("comment of %s = %q, want %q", name, got, want)
			}
		}
		if got := named(t, g, "schema.sql").Where(); got != "internal/store/schema.sql" {
			t.Errorf("Where() of a file = %q", got)
		}
	})
}

func node(id, label, file, location string) map[string]any {
	return map[string]any{
		"id": id, "label": label, "source_file": file, "source_location": location, "file_type": "code", "community": 1,
	}
}

func link(source, relation, target string) map[string]any {
	return map[string]any{"source": source, "target": target, "relation": relation, "confidence": "EXTRACTED"}
}

func graphJSON(t *testing.T, nodes, links []map[string]any) []byte {
	t.Helper()
	// graphify writes an empty list as [], never as null.
	nodes, links = append([]map[string]any{}, nodes...), append([]map[string]any{}, links...)
	data, err := json.Marshal(map[string]any{
		"graph": map[string]any{"graphify_version": ExtractorVersion}, "nodes": nodes, "links": links,
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// readMade reads a hand-made graph whose nodes are all in a.ts.
func readMade(t *testing.T, nodes, links []map[string]any) *Graph {
	t.Helper()
	g, err := FromGraphify(bytes.NewReader(graphJSON(t, nodes, links)), fstest.MapFS{}, []string{"a.ts"})
	if err != nil {
		t.Fatalf("FromGraphify() error = %v", err)
	}
	return g
}

// iface is an interface I with the methods named, and a type beside it for each of the dispatches.
func iface(methods []string, dispatches int) (nodes, links []map[string]any) {
	add := func(id, label string) { nodes = append(nodes, node(id, label, "a.ts", "")) }
	add("i", "I")
	for _, m := range methods {
		add("i_"+m, "."+m+"()")
		links = append(links, link("i", "method", "i_"+m))
	}
	for _, name := range []string{"A", "B", "C", "D"}[:dispatches] {
		id := strings.ToLower(name)
		add(id, name)
		add(id+"_m", ".m()")
		links = append(links, link(id, "method", id+"_m"), link("i_m", "dispatches_to", id+"_m"))
	}
	return nodes, links
}

func count(links []string, part string) int {
	n := 0
	for _, l := range links {
		if strings.Contains(l, part) {
			n++
		}
	}
	return n
}

func TestFromGraphify_Dispatch(t *testing.T) {
	// with adds one link.
	with := func(source, relation, target string) func(nodes, links []map[string]any) ([]map[string]any, []map[string]any) {
		return func(nodes, links []map[string]any) ([]map[string]any, []map[string]any) {
			return nodes, append(links, link(source, relation, target))
		}
	}
	tests := []struct {
		name        string
		methods     []string
		dispatches  int
		change      func(nodes, links []map[string]any) ([]map[string]any, []map[string]any)
		dispatched  int
		implemented int
	}{
		{name: "one method, four types", methods: []string{"m"}, dispatches: 4},
		{name: "one method, three types", methods: []string{"m"}, dispatches: 3, dispatched: 3, implemented: 3},
		{name: "two methods, four types", methods: []string{"m", "n"}, dispatches: 4, dispatched: 4, implemented: 4},
		{name: "a method that is not kept does not count", methods: []string{"m"}, dispatches: 4, change: with("i", "method", "gone")},
		{
			name: "a dispatch to what is not kept does not count", methods: []string{"m"}, dispatches: 3,
			change: with("i_m", "dispatches_to", "gone"), dispatched: 3, implemented: 3,
		},
		{name: "already linked", methods: []string{"m"}, dispatches: 1, change: with("a", "references", "i"), dispatched: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes, links := iface(tt.methods, tt.dispatches)
			if tt.change != nil {
				nodes, links = tt.change(nodes, links)
			}
			got := printed(readMade(t, nodes, links))
			if n := count(got, "dispatches_to"); n != tt.dispatched {
				t.Errorf("%d dispatches_to links, want %d: %v", n, tt.dispatched, got)
			}
			if n := count(got, "I ~implemented_by>"); n != tt.implemented {
				t.Errorf("%d implemented_by links, want %d: %v", n, tt.implemented, got)
			}
		})
	}
}

func TestFromGraphify_OneLinkForAPair(t *testing.T) {
	nodes := []map[string]any{node("a", "A", "a.ts", ""), node("b", "B", "a.ts", ""), node("c", "C", "a.ts", "")}
	links := []map[string]any{
		link("a", "contains", "b"), link("b", "calls", "a"), link("a", "references", "b"),
		link("a", "calls", "c"), link("a", "contains", "c"),
		link("a", "calls", "a"), link("a", "calls", "gone"), link("gone", "calls", "a"),
	}
	got := printed(readMade(t, nodes, links))
	if want := []string{"A -calls> C", "B -calls> A"}; !slices.Equal(got, want) {
		t.Errorf("links = %v, want %v", got, want)
	}
}

func TestFromGraphify_HostileNodes(t *testing.T) {
	long := strings.Repeat("é", 201)
	at := func(id string, location any) map[string]any {
		n := node(id, id, "a.ts", "")
		n["source_location"] = location
		return n
	}
	in := func(id string, community any) map[string]any {
		n := node(id, id, "a.ts", "L1")
		n["community"] = community
		return n
	}
	lost := node("c_missing", "c_missing", "a.ts", "L1")
	delete(lost, "community")
	rationale := node("r", strings.Repeat("why\n", 200), "a.ts", "L1")
	rationale["file_type"] = "rationale"
	nodes := []map[string]any{
		node("dup", "first", "a.ts", "L2"), node("dup", "second", "a.ts", "L3"),
		node("out", "outside", "", ""), node("out", "inside", "a.ts", "L2"),
		node("long", long, "a.ts", "L1"), node("m", ".m()", "a.ts", "L1"), node("orphan", ".o()", "a.ts", "L1"),
		at("l_empty", ""), at("l_null", nil), at("l_zero", "L0"), at("l_minus", "L-3"), at("l_word", "Lx"),
		at("l_huge", "L99999999999999999999"), at("l_number", 12), at("l_past", "L4"), at("l_last", "L3"),
		in("c_fine", 7), in("c_string", "7"), in("c_part", 1.5), in("c_minus", -1), in("c_null", nil), lost,
		rationale,
	}
	links := []map[string]any{link("long", "method", "m"), link("r", "rationale_for", "l_last")}
	code := fstest.MapFS{"a.ts": {Data: []byte("one\n// two\nthree\n")}}

	g, community, err := read(bytes.NewReader(graphJSON(t, nodes, links)), code, []string{"a.ts"}, graphifyLimits)
	if err != nil {
		t.Fatalf("read() error = %v", err)
	}
	byID, groups := map[string]Node{}, map[string]int{}
	for i, n := range g.Nodes {
		byID[n.ID], groups[n.ID] = n, community[i]
	}
	if len(community) != len(g.Nodes) {
		t.Fatalf("%d communities for %d nodes", len(community), len(g.Nodes))
	}
	if got := byID["dup"]; got.Name != "first" || got.Line != 2 {
		t.Errorf("a duplicate ID kept %q at line %d, want the first", got.Name, got.Line)
	}
	if _, kept := byID["out"]; kept {
		t.Error("a duplicate ID took the second node where the first is outside")
	}
	if _, kept := byID["r"]; kept {
		t.Error("a rationale is a node")
	}
	if got, want := byID["long"].Name, strings.Repeat("é", 200); got != want {
		t.Errorf("a long name has %d bytes, want %d", len(got), len(want))
	}
	if got, want := byID["m"].Name, strings.Repeat("é", 200); got != want {
		t.Errorf("a method of a long type has %d bytes, want %d", len(got), len(want))
	}
	if got := byID["orphan"].Name; got != ".o()" {
		t.Errorf("a method without a type is named %q", got)
	}
	for _, id := range []string{"l_empty", "l_null", "l_zero", "l_minus", "l_word", "l_huge", "l_number", "l_past"} {
		if n, kept := byID[id]; !kept || n.Line != 0 || n.Comment != "" {
			t.Errorf("%s: kept %v, line %d, comment %q; want kept, 0, none", id, kept, n.Line, n.Comment)
		}
	}
	if got := byID["l_last"]; got.Line != 3 || len(got.Comment) != 400 || !strings.HasPrefix(got.Comment, "why why ") {
		t.Errorf("the rationale's node has line %d and comment %q", got.Line, got.Comment)
	}
	if got := byID["dup"].Comment; got != "" {
		t.Errorf("line 2 has comment %q", got)
	}
	if got := groups["c_fine"]; got != 7 {
		t.Errorf("community = %d, want 7", got)
	}
	for _, id := range []string{"c_string", "c_part", "c_minus", "c_null", "c_missing"} {
		if got := groups[id]; got != noCommunity {
			t.Errorf("%s is in community %d, want none", id, got)
		}
	}
}

// allocated is how many bytes FromGraphify allocates for a hand-made graph, all of it in a.ts.
func allocated(t *testing.T, nodes, links []map[string]any, source string) (*Graph, uint64) {
	t.Helper()
	data := graphJSON(t, nodes, links)
	code := fstest.MapFS{"a.ts": {Data: []byte(source)}}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	g, err := FromGraphify(bytes.NewReader(data), code, []string{"a.ts"})
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("FromGraphify() error = %v", err)
	}
	return g, after.TotalAlloc - before.TotalAlloc
}

// A long string must not be copied once for each node that takes a part of it.
func TestFromGraphify_LongStringsAreNotCopiedForEachNode(t *testing.T) {
	const long = 1 << 20

	t.Run("the name of a type with many methods", func(t *testing.T) {
		nodes := []map[string]any{node("t", strings.Repeat("T", long), "a.ts", "")}
		var links []map[string]any
		for i := range 500 {
			id := "m" + strconv.Itoa(i)
			nodes = append(nodes, node(id, ".m()", "a.ts", ""))
			links = append(links, link("t", "method", id))
		}
		g, bytes := allocated(t, nodes, links, "")
		if len(g.Nodes) != 501 || g.Nodes[0].Name != strings.Repeat("T", 200) {
			t.Fatalf("%d nodes, the first named with %d bytes", len(g.Nodes), len(g.Nodes[0].Name))
		}
		if bytes > 64<<20 {
			t.Errorf("allocated %d MB, want at most 64", bytes>>20)
		}
	})

	t.Run("a comment line above many definitions", func(t *testing.T) {
		source := "// Head.\n// " + strings.Repeat("x", long) + "\n"
		var nodes []map[string]any
		for i := range 99 {
			name := "A" + strconv.Itoa(i)
			source += "@d class " + name + " {}\n"
			nodes = append(nodes, node(name, name, "a.ts", "L"+strconv.Itoa(3+i)))
		}
		g, bytes := allocated(t, nodes, nil, source)
		for _, n := range g.Nodes {
			if len(n.Comment) != 400 || !strings.HasPrefix(n.Comment, "Head. x") {
				t.Fatalf("%s has a comment of %d bytes", n.Name, len(n.Comment))
			}
		}
		if bytes > 32<<20 {
			t.Errorf("allocated %d MB, want at most 32", bytes>>20)
		}
	})
}

// opened records the files read.
type opened struct {
	fs.FS
	names []string
}

func (o *opened) Open(name string) (fs.File, error) {
	o.names = append(o.names, name)
	return o.FS.Open(name)
}

// A file of the code that is gone leaves the graph without its comments. One that can't be read is
// no longer the file that was exported.
func TestFromGraphify_CodeThatCannotBeRead(t *testing.T) {
	nodes := []map[string]any{node("a", "a()", "a.ts", "L2")}
	g, err := FromGraphify(bytes.NewReader(graphJSON(t, nodes, nil)), unreadable{}, []string{"a.ts"})
	if g != nil || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("FromGraphify() = %v, %v; want fs.ErrPermission", g, err)
	}
}

type unreadable struct{}

func (unreadable) Open(string) (fs.File, error) { return nil, fs.ErrPermission }

func TestFromGraphify_Reads(t *testing.T) {
	code := &opened{FS: fstest.MapFS{
		"a.ts":      {Data: []byte("// One.\nfunction a() {}\n// Two.\nfunction b() {}\n")},
		"secret.ts": {Data: []byte("// Secret.\nfunction s() {}\n")},
	}}
	nodes := []map[string]any{
		node("a", "a()", "a.ts", "L2"), node("b", "b()", "a.ts", "L4"), node("s", "s()", "secret.ts", "L2"),
		node("up", "up()", "../up.ts", "L2"), node("gone", "gone()", "gone.ts", "L2"),
	}
	g, err := FromGraphify(bytes.NewReader(graphJSON(t, nodes, nil)), code, []string{"a.ts", "gone.ts"})
	if err != nil {
		t.Fatalf("FromGraphify() error = %v", err)
	}
	slices.Sort(code.names)
	if want := []string{"a.ts", "gone.ts"}; !slices.Equal(code.names, want) {
		t.Errorf("opened %v, want %v", code.names, want)
	}
	var got []string
	for _, n := range g.Nodes {
		got = append(got, n.Where()+" "+n.Comment)
	}
	if want := []string{"a.ts:2 One.", "a.ts:4 Two.", "gone.ts:2 "}; !slices.Equal(got, want) {
		t.Errorf("nodes = %q, want %q", got, want)
	}
}

func TestFromGraphify_OtherVersion(t *testing.T) {
	sample := sampleJSON(t)
	for name, data := range map[string][]byte{
		"a later one": bytes.Replace(sample, []byte(`"graphify_version": "0.9.138"`), []byte(`"graphify_version": "0.9.139"`), 1),
		"none":        bytes.Replace(sample, []byte(`"graphify_version": "0.9.138"`), []byte(`"other": "0.9.138"`), 1),
		"no graph":    []byte(`{"nodes": [], "links": []}`),
	} {
		if bytes.Equal(data, sample) {
			t.Fatalf("%s: the sample was not changed", name)
		}
		g, err := FromGraphify(bytes.NewReader(data), os.DirFS(sampleDir), sampleFiles(t))
		if !errors.Is(err, ErrExtractorVersion) || g != nil {
			t.Errorf("%s: FromGraphify() = %v, %v; want ErrExtractorVersion", name, g, err)
		}
	}
}

func TestFromGraphify_OddInput(t *testing.T) {
	sample := bytes.TrimSpace(sampleJSON(t))

	t.Run("links before nodes", func(t *testing.T) {
		var parts map[string]json.RawMessage
		if err := json.Unmarshal(sample, &parts); err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		data.WriteString(`{"hyperedges": [{"a": [1, {}]}], "links": `)
		data.Write(parts["links"])
		data.WriteString(`, "nodes": `)
		data.Write(parts["nodes"])
		data.WriteString(`, "graph": `)
		data.Write(parts["graph"])
		data.WriteString(`}`)
		if got, want := readSample(t, data.Bytes()), readSample(t, sample); !reflect.DeepEqual(got, want) {
			t.Errorf("%d nodes and %d links, want %d and %d", len(got.Nodes), len(got.Links), len(want.Nodes), len(want.Links))
		}
	})

	t.Run("a file that is not in the code", func(t *testing.T) {
		g, err := FromGraphify(bytes.NewReader(sample), fstest.MapFS{}, sampleFiles(t))
		if err != nil {
			t.Fatalf("FromGraphify() error = %v", err)
		}
		if len(g.Nodes) != 43 || len(g.Links) != 66 {
			t.Errorf("%d nodes and %d links, want 43 and 66", len(g.Nodes), len(g.Links))
		}
	})

	t.Run("nothing", func(t *testing.T) {
		g := readMade(t, nil, nil)
		if len(g.Nodes) != 0 || len(g.Links) != 0 || g.FilesRead() != 0 {
			t.Errorf("graph = %+v, want an empty one", g)
		}
	})

	t.Run("a cut file", func(t *testing.T) {
		files := sampleFiles(t)
		ends := []int{len(sample) - 1} // all but the closing brace
		for end := 0; end < len(sample); end += 101 {
			ends = append(ends, end)
		}
		for _, end := range ends {
			if g, err := FromGraphify(bytes.NewReader(sample[:end]), os.DirFS(sampleDir), files); err == nil || g != nil {
				t.Fatalf("cut after %d bytes: FromGraphify() = %v, %v; want an error", end, g, err)
			}
		}
	})

	t.Run("another shape", func(t *testing.T) {
		for _, data := range []string{`[]`, `"graph"`, `{"nodes": {}}`, `{"links": 1}`, `{"nodes": [1]}`, `{"links": [[]]}`, `{"graph": []}`} {
			if _, err := FromGraphify(strings.NewReader(data), fstest.MapFS{}, nil); err == nil {
				t.Errorf("FromGraphify(%s) gave no error", data)
			}
		}
	})
}

// The extractor has parsed code that nobody reviewed, and what the worker holds of its answer is
// bounded, whatever is in it.
func TestFromGraphify_TooLarge(t *testing.T) {
	// decoded reads a graph of these members with room for all but the one limit under test.
	decoded := func(limit func(*extractionLimits), members string) error {
		limits := extractionLimits{nodes: 1 << 20, links: 1 << 20, text: 1 << 30, value: 1 << 20}
		limit(&limits)
		data := `{"graph": {"graphify_version": "` + ExtractorVersion + `"}, ` + members + `}`
		_, err := decodeExtraction(strings.NewReader(data), []string{"a.ts"}, limits)
		return err
	}
	list := func(name string, n int, one func(i int) string) string {
		all := make([]string, n)
		for i := range all {
			all[i] = one(i)
		}
		return `"` + name + `": [` + strings.Join(all, ",") + `]`
	}
	outside := func(i int) string { return `{"id": "n` + strconv.Itoa(i) + `"}` }
	same := func(int) string { return `{"id": "n", "source_file": "a.ts"}` }
	call := func(int) string { return `{"source": "a", "target": "b", "relation": "calls"}` }
	x := func(n int) string { return strings.Repeat("x", n) }

	nodes := func(l *extractionLimits) { l.nodes = 3 }
	links := func(l *extractionLimits) { l.links = 3 }
	// Three words of 100 bytes, and what each of them costs beside its text.
	text := func(l *extractionLimits) { l.text = 3 * (100 + wordCost) }
	value := func(l *extractionLimits) { l.value = 10_000 }
	for _, tt := range []struct {
		name           string
		limit          func(*extractionLimits)
		within, beyond string
	}{
		{"nodes that are not kept", nodes, list("nodes", 3, outside), list("nodes", 4, outside)},
		{"nodes of one ID", nodes, list("nodes", 3, same), list("nodes", 4, same)},
		{"links", links, list("links", 3, call), list("links", 4, call)},
		{
			"the words of links", text,
			`"links": [{"source": "a` + x(99) + `", "target": "b` + x(99) + `", "relation": ""}, {"source": "a` + x(99) + `", "target": "a` + x(99) + `", "relation": ""}]`,
			`"links": [{"source": "a` + x(99) + `", "target": "b` + x(99) + `", "relation": ""}, {"source": "c` + x(99) + `", "target": "", "relation": ""}]`,
		},
		{
			"labels", text, // the words "n" and "a.ts" cost 69
			`"nodes": [{"id": "n", "source_file": "a.ts", "label": "` + x(300) + `"}]`,
			`"nodes": [{"id": "n", "source_file": "a.ts", "label": "` + x(400) + `"}]`,
		},
		{
			"docstrings", text, // cut at 400 characters
			`"nodes": [{"id": "n", "file_type": "rationale", "label": "` + x(300) + `"}]`,
			`"nodes": [{"id": "n", "file_type": "rationale", "label": "` + x(9000) + `"}]`,
		},
		{"one node", value, `"nodes": [{"other": "` + x(9_000) + `"}]`, `"nodes": [{"other": "` + x(30_000) + `"}]`},
		{"one value that is not read", value, `"other": "` + x(9_000) + `"`, `"other": "` + x(30_000) + `"`},
		{"many small values", value, `"other": [` + strings.TrimSuffix(strings.Repeat(`"x",`, 9_000), ",") + `]`, `"other": "` + x(30_000) + `"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := decoded(tt.limit, tt.within); err != nil {
				t.Errorf("within the limit: %v", err)
			}
			if err := decoded(tt.limit, tt.beyond); !errors.Is(err, ErrTooLarge) {
				t.Errorf("beyond the limit: %v, want ErrTooLarge", err)
			}
		})
	}

	// What reading adds to the file's own nodes and links counts as they do.
	for _, tt := range []struct {
		name   string
		limits extractionLimits
		graph  func(n int) (nodes, links []map[string]any)
		within int
	}{
		// Each method of a type takes up to 800 bytes of the type's name into its own.
		{"the names of methods", extractionLimits{nodes: 100, links: 100, value: 1 << 20, text: 10 * 900, stored: 1 << 20}, func(n int) (nodes, links []map[string]any) {
			nodes = append(nodes, node("t", strings.Repeat("\U0001F600", 200), "a.ts", ""))
			for i := range n {
				id := strconv.Itoa(i)
				nodes, links = append(nodes, node(id, ".m()", "a.ts", "")), append(links, link("t", "method", id))
			}
			return nodes, links
		}, 8},
		// Each dispatch from an interface's method to a type's gives the two types a link as well.
		{"links between types", extractionLimits{nodes: 100, links: 4 + 2*10, value: 1 << 20, text: 1 << 20, stored: 1 << 20}, func(n int) (nodes, links []map[string]any) {
			for _, id := range []string{"i", "i_m", "i_n", "a", "a_m"} {
				nodes = append(nodes, node(id, id, "a.ts", ""))
			}
			links = append(links, link("i", "method", "i_m"), link("i", "method", "i_n"), link("a", "method", "a_m"), link("i", "calls", "a"))
			for range n {
				links = append(links, link("i_m", "dispatches_to", "a_m"))
			}
			return nodes, links
		}, 10},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for n, want := range map[int]error{tt.within: nil, tt.within + 3: ErrTooLarge} {
				nodes, links := tt.graph(n)
				_, _, err := read(bytes.NewReader(graphJSON(t, nodes, links)), fstest.MapFS{}, []string{"a.ts"}, tt.limits)
				if !errors.Is(err, want) {
					t.Errorf("%d of them: %v, want %v", n, err, want)
				}
			}
		})
	}

	// A slice of its words takes 8 times the bytes of a docstring made for it.
	t.Run("one docstring", func(t *testing.T) {
		for length, want := range map[int]error{900_000: nil, 2_200_000: ErrTooLarge} {
			nodes := []map[string]any{{"id": "r", "file_type": "rationale", "label": strings.Repeat("a ", length/2)}}
			if _, err := FromGraphify(bytes.NewReader(graphJSON(t, nodes, nil)), fstest.MapFS{}, nil); !errors.Is(err, want) {
				t.Errorf("of %d bytes: %v, want %v", length, err, want)
			}
		}
	})

	// What no stored graph could hold is refused before its comments and groups are made.
	t.Run("what can't be stored", func(t *testing.T) {
		sample, files := sampleJSON(t), sampleFiles(t)
		g := readSample(t, sample)
		least := g.leastStored()
		for i := range g.Nodes {
			least -= len(g.Nodes[i].Comment)
		}
		for stored, want := range map[int]error{least - 1: ErrTooLarge, 1 << 20: nil} {
			limits := graphifyLimits
			limits.stored = stored
			if _, _, err := read(bytes.NewReader(sample), fstest.MapFS{}, files, limits); !errors.Is(err, want) {
				t.Errorf("room for %d bytes: %v, want %v", stored, err, want)
			}
		}
	})

	// A comment is shared by the definitions under it, so a small file can give each of many nodes
	// the longest one: more in all than a graph may hold when it is stored. The rest of a node
	// takes 26 bytes there.
	t.Run("comments", func(t *testing.T) {
		code := fstest.MapFS{"a.ts": {Data: []byte("// " + strings.Repeat("\U0001F600", 400) + "\nfunction a() {}\n")}}
		nodes := make([]map[string]any, maxStoredBytes/1626+1)
		for i := range nodes {
			nodes[i] = node(strconv.Itoa(10_000+i), "a()", "a.ts", "L2")
		}
		_, err := FromGraphify(bytes.NewReader(graphJSON(t, nodes, nil)), code, []string{"a.ts"})
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%d comments of 1600 bytes: %v, want ErrTooLarge", len(nodes), err)
		}
		if g, err := FromGraphify(bytes.NewReader(graphJSON(t, nodes[1:], nil)), code, []string{"a.ts"}); err != nil || len(g.Nodes[0].Comment) != 1600 {
			t.Errorf("one less: %v, want no error and whole comments", err)
		}
	})

	// Weaver's own graph.json at commit 34fe02eb: 15,949 nodes; 89,896 links, 1,510 of them
	// dispatches; 17,472 words that take 716 KB, 253 KB of labels and 132 KB of joined names; and
	// no value over 5 KB, and none over 15 KB in Loom's. A docstring is cut into words, at 16 bytes for each, before it is
	// counted: so one value may not be large either.
	if l := graphifyLimits; l.nodes < 25*15_949 || l.links < 25*(89_896+1_510) || l.text < 25*(715_985+17_472*wordCost+253_098+131_533) || l.value < 25*15_000 || l.value > 1<<20 {
		t.Errorf("the limits are %+v, want room for 25 times Weaver's own", l)
	}
}

// Every answer repeats an ID or a relation at each node or link it stands with. The longest in
// three real graphs have 120 and 14 bytes.
func TestFromGraphify_LeavesOutOverlongNames(t *testing.T) {
	id500, id501 := strings.Repeat("i", 500), strings.Repeat("j", 501)
	calls50, calls51 := strings.Repeat("r", 50), strings.Repeat("s", 51)
	nodes := []map[string]any{
		node("a", "A", "a.ts", ""), node(id500, "B", "a.ts", ""), node("c", "C", "a.ts", ""),
		node(id501, "left", "b.ts", ""), // all there is in b.ts
	}
	links := []map[string]any{
		link("a", calls50, id500), link("a", calls51, "c"), link("a", "calls", id501), link(id501, "calls", "c"),
	}
	g, err := FromGraphify(bytes.NewReader(graphJSON(t, nodes, links)), fstest.MapFS{}, []string{"a.ts", "b.ts"})
	if err != nil {
		t.Fatalf("FromGraphify() error = %v", err)
	}
	var names []string
	for _, n := range g.Nodes {
		names = append(names, n.Name)
	}
	if want := []string{"A", "C", "B"}; !slices.Equal(names, want) { // by ID
		t.Errorf("nodes = %v, want %v", names, want)
	}
	if want := []string{"A -" + calls50 + "> B"}; !slices.Equal(printed(g), want) {
		t.Errorf("links = %v, want %v", printed(g), want)
	}
	if got := g.FilesRead(); got != 1 {
		t.Errorf("FilesRead() = %d, want 1", got)
	}
}
