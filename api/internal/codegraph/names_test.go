package codegraph

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// found writes what Find gives as the nodes' "name path:line".
func found(t *testing.T, x *Index, name string) []string {
	t.Helper()
	nodes, err := x.Find(name)
	if err != nil {
		t.Errorf("Find(%q) error = %v", name, err)
		return nil
	}
	if !slices.IsSorted(nodes) {
		t.Errorf("Find(%q) = %v, not by ID", name, nodes)
	}
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = x.Graph().Nodes[n].Name + " " + x.Graph().Nodes[n].Where()
	}
	return out
}

func idsFound(t *testing.T, x *Index, name string) string {
	t.Helper()
	nodes, err := x.Find(name)
	if err != nil {
		return err.Error()
	}
	var ids []string
	for _, n := range nodes {
		ids = append(ids, x.Graph().Nodes[n].ID)
	}
	return strings.Join(ids, " ")
}

func TestFind_Sample(t *testing.T) {
	x := sampleIndex(t)
	place := []string{"OrderService.Place() internal/service/orders.go:30"}
	for _, name := range []string{
		"OrderService.Place", "OrderService.Place()", "Place", "place", " Place\n",
		"internal/service/orders.go:30", "internal/service/orders.go:Place", "service_orderservice_place",
		"INTERNAL/SERVICE/ORDERS.GO:place()", "internal/service/orders.go:OrderService.Place",
	} {
		if got := found(t, x, name); !slices.Equal(got, place) {
			t.Errorf("Find(%q) = %v, want %v", name, got, place)
		}
	}
	if got := found(t, x, "internal/service/orders.go"); !slices.Equal(got, []string{"service/orders.go internal/service/orders.go"}) {
		t.Errorf("Find of a path = %v", got)
	}
	if got := found(t, x, "Order"); len(got) != 2 {
		t.Errorf("Find(Order) = %v, want two", got)
	}
	if got := found(t, x, "Send"); len(got) != 5 {
		t.Errorf("Find(Send) = %v, want five", got)
	}
}

func TestFind_AFileWithoutANode(t *testing.T) {
	x := made(t, []Node{
		def("a", "one()", "lib.ts"),
		def("b", "two()", "lib.ts"),
		def("c", "three()", "c.ts"),
		def("d", "one()", "Lib.ts"),
	}, calls(1, 2))

	if got := idsFound(t, x, "lib.ts"); got != "b" {
		t.Errorf("Find(lib.ts) = %s, want b, the most linked node in it", got)
	}
	if got := idsFound(t, x, "Lib.ts"); got != "d" {
		t.Errorf("Find(Lib.ts) = %s, want d: the same case wins", got)
	}
	if got := idsFound(t, x, "LIB.TS"); got != "b d" {
		t.Errorf("Find(LIB.TS) = %s, want one of each path", got)
	}
}

func TestFind_NotFoundAndAmbiguous(t *testing.T) {
	var nodes []Node
	for i := range 11 {
		n := def("n"+strconv.Itoa(10+i), "X"+strconv.Itoa(i)+".Create()", "x.ts")
		n.Line = i + 1
		nodes = append(nodes, n)
	}
	nodes = append(nodes, def("o1", "other()", "o.ts"), def("o2", "another()", "o.ts"))
	// The last Create and one other have more links than the rest.
	x := made(t, nodes, calls(10, 11), calls(10, 12), calls(12, 3))

	_, err := x.Find("Create")
	var ambiguous *AmbiguousError
	if !errors.As(err, &ambiguous) {
		t.Fatalf("Find(Create) error = %v, want an AmbiguousError", err)
	}
	want := []string{
		"X10.Create() x.ts:11", "X3.Create() x.ts:4", "X0.Create() x.ts:1", "X1.Create() x.ts:2",
		"X2.Create() x.ts:3", "X4.Create() x.ts:5", "X5.Create() x.ts:6", "X6.Create() x.ts:7",
		"X7.Create() x.ts:8", "X8.Create() x.ts:9",
	}
	if ambiguous.Name != "Create" || ambiguous.Fits != 11 || !slices.Equal(ambiguous.Candidates, want) {
		t.Errorf("AmbiguousError = %+v, want Create, 11 and %v", ambiguous, want)
	}
	if msg := err.Error(); !strings.Contains(msg, "Create") || !strings.Contains(msg, "11") {
		t.Errorf("Error() = %q", msg)
	}

	// Ten are all given.
	ten := made(t, nodes[:10])
	if got := found(t, ten, "Create"); len(got) != 10 {
		t.Errorf("Find(Create) of ten = %d nodes", len(got))
	}

	for _, name := range []string{"Destroy", "", "   ", "()", "x.ts:99", "x.ts:Destroy", "x.ts:", ":1", "N10"} {
		_, err := x.Find(name)
		var missing *NotFoundError
		if !errors.As(err, &missing) {
			t.Errorf("Find(%q) error = %v, want a NotFoundError", name, err)
		} else if missing.Name != strings.TrimSpace(name) {
			t.Errorf("Find(%q): Name = %q", name, missing.Name)
		}
	}
	if _, err := NewIndex(&Graph{}, "shop").Find("a"); err == nil {
		t.Error("an empty graph found a name")
	}
}

// Each pair of attempts is set against each other: a name that both would take gives the node of
// the one tried first.
func TestFind_OrderOfAttempts(t *testing.T) {
	line := func(n Node, at int) Node { n.Line = at; return n }
	x := made(t, []Node{
		def("a", "Place()", "a.ts"),          // a full name
		def("b", "Shop.Place()", "a.ts"),     // a bare name
		def("c", "Shop.stock()", "c.ts"),     // a bare name in this case
		def("d", "Stock()", "c.ts"),          // a full name in another
		def("e", "lib.ts", "lib.ts"),         // a file
		def("f", "lib.ts", "f.ts"),           // a definition named like that path
		line(def("g", "seven()", "g.ts"), 7), // a line
		def("h", "g.ts:7", "h.ts"),           // a name that reads as one
		def("i", "count()", "i.ts"),          // a path and a name in it
		def("j", "i.ts:count", "j.ts"),       // a name that reads as that
		def("k", "kay()", "k.ts"),            // a node whose ID is the next one's name
		def("l", "k", "l.ts"),
	})
	for name, want := range map[string]string{
		"Place":      "a",
		"stock":      "c",
		"STOCK":      "d",
		"lib.ts":     "e",
		"g.ts:7":     "g",
		"i.ts:count": "i",
		"k":          "l",
		"kay":        "k",
	} {
		if got := idsFound(t, x, name); got != want {
			t.Errorf("Find(%q) = %s, want %s", name, got, want)
		}
	}
}

func TestFind_Colons(t *testing.T) {
	x := made(t, []Node{
		def("a", "Foo::bar()", "src/a.rs"),
		def("b", "Foo::bar()", "c:/b.rs"),
		def("c", "other()", "c:/b.rs"),
	})
	for name, want := range map[string]string{
		"Foo::bar":            "a b",
		"src/a.rs:Foo::bar()": "a",
		"c:/b.rs:Foo::bar":    "b",
		"c:/b.rs:other":       "c",
		"C:/B.RS:OTHER()":     "c",
	} {
		if got := idsFound(t, x, name); got != want {
			t.Errorf("Find(%q) = %s, want %s", name, got, want)
		}
	}
	// A name of nothing but colons ends.
	if _, err := x.Find(strings.Repeat(":", 100_000)); err == nil {
		t.Error("colons were found")
	}
}

func TestFindGroup(t *testing.T) {
	x := sampleIndex(t)
	groups := x.Graph().Groups
	want := slices.IndexFunc(groups, func(g Group) bool { return g.Name == "OrderService" })
	if want < 0 {
		t.Fatalf("no group is named OrderService: %v", groups)
	}
	for _, name := range []string{
		groups[want].ID, "OrderService", "OrderService · internal/service", "orderservice",
		"ORDERSERVICE · Internal/Service", " OrderService ",
	} {
		if got, err := x.FindGroup(name); err != nil || got != want {
			t.Errorf("FindGroup(%q) = %d, %v; want %d", name, got, err, want)
		}
	}
	for _, name := range []string{"Nothing", "", "()", "OrderService · web", strings.ToUpper(groups[want].ID)} {
		_, err := x.FindGroup(name)
		var missing *NotFoundError
		if !errors.As(err, &missing) {
			t.Errorf("FindGroup(%q) error = %v, want a NotFoundError", name, err)
		}
	}
}

func TestFindGroup_Ambiguous(t *testing.T) {
	g := &Graph{Nodes: []Node{
		def("a", "Run()", "x/a.ts"), def("b", "Run()", "y/b.ts"), def("c", "Run()", "c.ts"),
		def("d", "other()", "x/a.ts"), def("e", "run()", "z/e.ts"),
	}}
	g.Groups = []Group{
		{ID: "a", Name: "Run()", Place: "x"}, {ID: "b", Name: "Run()", Place: "y"}, {ID: "c", Name: "Run()"},
		{ID: "e", Name: "run()", Place: "z"},
	}
	for i, group := range []int{0, 1, 2, 0, 3} {
		g.Nodes[i].Group = group
	}
	g.Links = []Link{calls(1, 3)}
	x := NewIndex(g, "shop")

	_, err := x.FindGroup("Run")
	var ambiguous *AmbiguousError
	if !errors.As(err, &ambiguous) {
		t.Fatalf("FindGroup(Run) error = %v, want an AmbiguousError", err)
	}
	// The most linked first.
	want := []string{"Run() · y", "Run() · x", "Run() · "}
	for i := range want {
		want[i] = strings.TrimSpace(want[i])
	}
	if ambiguous.Fits != 3 || !slices.Equal(ambiguous.Candidates, want) {
		t.Errorf("AmbiguousError = %+v, want 3 and %v", ambiguous, want)
	}
	// Every candidate can be given back.
	for i, group := range []int{1, 0, 2} {
		if got, err := x.FindGroup(want[i]); err != nil || got != group {
			t.Errorf("FindGroup(%q) = %d, %v; want %d", want[i], got, err, group)
		}
	}
	for name, group := range map[string]int{"run": 3, "Run · x": 0, "run() · Y": 1, "c": 2} {
		if got, err := x.FindGroup(name); err != nil || got != group {
			t.Errorf("FindGroup(%q) = %d, %v; want %d", name, got, err, group)
		}
	}
}

func TestByID(t *testing.T) {
	x := sampleIndex(t)
	for i, n := range x.Graph().Nodes {
		if got, ok := x.ByID(n.ID); !ok || got != i {
			t.Errorf("ByID(%q) = %d, %v; want %d", n.ID, got, ok, i)
		}
	}
	for _, id := range []string{"OrderService.Place()", "internal/service/orders.go", "", "SERVICE_ORDERSERVICE_PLACE"} {
		if got, ok := x.ByID(id); ok {
			t.Errorf("ByID(%q) = %d", id, got)
		}
	}
	if _, ok := NewIndex(&Graph{}, "shop").ByID("a"); ok {
		t.Error("an empty graph has a node")
	}
}
