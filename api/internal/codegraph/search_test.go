package codegraph

import (
	"fmt"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func sampleIndex(t *testing.T) *Index {
	t.Helper()
	return NewIndex(readSample(t, sampleJSON(t)), "shop")
}

// def is a hand-made node, of the kind its name and path give it.
func def(id, name, path string) Node {
	return Node{ID: id, Name: name, Path: path, Kind: kindOf(name, path)}
}

func commented(n Node, comment string) Node {
	n.Comment = comment
	return n
}

// made is an index over a hand-made graph of one group. The nodes are in ID order and the links by
// From, then To, as a graph's are.
func made(t *testing.T, nodes []Node, links ...Link) *Index {
	t.Helper()
	g := &Graph{Nodes: nodes, Links: links}
	if len(nodes) > 0 {
		g.Groups = []Group{{ID: nodes[0].ID, Name: nodes[0].Name}}
	}
	if !slices.IsSortedFunc(nodes, func(a, b Node) int { return strings.Compare(a.ID, b.ID) }) {
		t.Fatal("the hand-made nodes are not in ID order")
	}
	if !slices.IsSortedFunc(links, func(a, b Link) int {
		if a.From != b.From {
			return a.From - b.From
		}
		return a.To - b.To
	}) {
		t.Fatal("the hand-made links are not ordered")
	}
	return NewIndex(g, "shop")
}

func calls(from, to int) Link { return Link{From: from, To: to, Relation: "calls"} }

func namesOf(x *Index, nodes []int) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, x.Graph().Nodes[n].Name)
	}
	return out
}

func linksOf(x *Index, links []int) []string {
	g := &Graph{Nodes: x.Graph().Nodes}
	for _, l := range links {
		g.Links = append(g.Links, x.Graph().Links[l])
	}
	return printed(g)
}

func TestSearch_Sample(t *testing.T) {
	x := sampleIndex(t)

	t.Run("how an order's price is worked out", func(t *testing.T) {
		got := x.Search("how is an order's price worked out?", 8, true)
		want := []string{
			"OrderService.Place()", "OrderRow()", "orders_by_price", "discount()",
			"Order", "OrderRepository", "OrdersPage()", "OrderService",
		}
		if names := namesOf(x, got.Nodes); !slices.Equal(names, want) {
			t.Fatalf("nodes = %v, want %v", names, want)
		}
		if path := x.Graph().Nodes[got.Nodes[4]].Path; path != "web/src/api/orders.ts" {
			t.Errorf("the Order found is in %s", path)
		}
		if !slices.Equal(got.Unknown, []string{"worked"}) || got.Matched != 29 {
			t.Errorf("Unknown = %q, Matched = %d; want worked and 29", got.Unknown, got.Matched)
		}
		links := linksOf(x, got.Links)
		slices.Sort(links)
		wantLinks := []string{
			"OrderService -method> OrderService.Place()",
			"OrderService.Place() -calls> discount()",
			"OrdersPage() -calls> OrderRow()",
		}
		if !slices.Equal(links, wantLinks) {
			t.Errorf("links = %v, want %v", links, wantLinks)
		}
		if !slices.IsSorted(got.Links) {
			t.Errorf("the links are not in the graph's order: %v", got.Links)
		}
	})

	t.Run("where a discount is applied", func(t *testing.T) {
		got := x.Search("where is a discount applied?", 4, true)
		want := []string{"OrderService.Place()", "discount()", "OrderService", "OrderHandler.ServeHTTP()"}
		if names := namesOf(x, got.Nodes); !slices.Equal(names, want) || got.Matched != 2 {
			t.Errorf("nodes = %v, Matched = %d; want %v and 2", names, got.Matched, want)
		}
	})

	for question, unknown := range map[string]string{"the shop's zebra": "zebra", "how does it work?": "work"} {
		t.Run(question, func(t *testing.T) {
			got := x.Search(question, 30, true)
			if len(got.Nodes) != 0 || len(got.Links) != 0 || got.Matched != 0 || !slices.Equal(got.Unknown, []string{unknown}) {
				t.Errorf("Search() = %+v, want only %q unknown", got, unknown)
			}
		})
	}

	t.Run("a name in a question comes first", func(t *testing.T) {
		got := x.Search("who calls SaveOrder?", 30, true)
		names := namesOf(x, got.Nodes)
		if len(names) < 2 {
			t.Fatalf("nodes = %v", names)
		}
		first := slices.Sorted(slices.Values(names[:2]))
		if want := []string{"OrderRepository.SaveOrder()", "OrderStore.SaveOrder()"}; !slices.Equal(first, want) {
			t.Errorf("the first two are %v, want %v", first, want)
		}
	})
}

func TestSearch_MatchesOnly_Sample(t *testing.T) {
	x := sampleIndex(t)
	for _, tt := range []struct {
		question string
		want     []string
	}{
		{"order", []string{"Order", "Order", "OrderService", "OrderService.Place()", "OrderStore", "OrderRepository"}},
		{"price list", []string{"OrdersPage()"}},
		{"discount", []string{"discount()", "OrderService.Place()"}},
	} {
		got := namesOf(x, x.Search(tt.question, 30, false).Nodes)
		if len(got) < len(tt.want) || !slices.Equal(got[:len(tt.want)], tt.want) {
			t.Errorf("Search(%q) = %v, want it to begin %v", tt.question, got, tt.want)
		}
	}
}

func TestSearch_MatchesOnly_Order(t *testing.T) {
	// Each node is matched in one way only. d and e have more links than the nodes above them.
	x := made(t, []Node{
		def("a", "Zed.Run()", "a.ts"),                        // the bare name equals
		def("b", "runner()", "b.ts"),                         // the name starts with it
		def("c", "x()", "run/c.ts"),                          // the path starts with it
		def("d", "rerunAll()", "d.ts"),                       // the name contains it
		def("e", "x()", "lib/run.ts"),                        // the path contains it
		commented(def("f", "f()", "f.ts"), "Keeps the run."), // only its words
		def("g", "other()", "g.ts"),
		def("h", "x()", "lib/run.tsx"), // the path contains it, or starts with a longer one
	}, calls(2, 6), calls(3, 4), calls(3, 6), calls(4, 6))

	got := x.Search("Run", 30, false)

	// Most linked first within each of the three, then the lower ID.
	want := []string{"a", "c", "b", "d", "e", "h", "f"}
	var ids []string
	for _, n := range got.Nodes {
		ids = append(ids, x.Graph().Nodes[n].ID)
	}
	if !slices.Equal(ids, want) {
		t.Errorf("Search() = %v, want %v", ids, want)
	}
	for _, q := range []string{"run.ts", "lib/run.ts", "LIB/RUN.TS"} {
		if got := x.Search(q, 30, false); len(got.Nodes) == 0 || got.Nodes[0] != 4 {
			t.Errorf("Search(%q) = %v, want the node of lib/run.ts first", q, got.Nodes)
		}
	}
	// Nothing is left of "()" once its brackets are cut, and every name contains nothing.
	if got := x.Search("()", 30, false); len(got.Nodes) != 0 {
		t.Errorf("Search(()) = %v", namesOf(x, got.Nodes))
	}
	if got := x.Search("run()", 30, false); len(got.Nodes) == 0 || got.Nodes[0] != 0 {
		t.Errorf("Search(run()) = %v, want Zed.Run() first", namesOf(x, got.Nodes))
	}
	if got := x.Search("Run", 2, false); len(got.Nodes) != 2 {
		t.Errorf("a limit of 2 gave %d nodes", len(got.Nodes))
	}
}

func TestSearch_ANameWithoutWords(t *testing.T) {
	x := made(t, []Node{
		def("a", "x()", "zebra/stripes.ts"),
		commented(def("b", "_", "b.ts"), "Zebra stripes."),
		def("c", "zebraStripes()", "c.ts"),
	})

	found, _ := x.scores("zebra stripes")
	for _, h := range found {
		if math.IsNaN(h.score) || math.IsInf(h.score, 0) || h.score <= 0 {
			t.Errorf("the score of %s is %v", x.Graph().Nodes[h.node].Name, h.score)
		}
	}
	got := namesOf(x, x.Search("zebra stripes", 30, false).Nodes)
	if want := []string{"zebraStripes()", "_", "x()"}; !slices.Equal(got, want) {
		t.Errorf("Search() = %v, want %v", got, want)
	}
}

func TestSearch_OwnName(t *testing.T) {
	x := NewIndex(&Graph{}, "task-runner")
	for question, want := range map[string][]string{
		"how does task-runner start a task": {"start", "task"},
		"Task Runner task runner":           nil,
		"does the runner run a task?":       {"runner", "task"},
	} {
		if got := x.Search(question, 30, true).Unknown; !slices.Equal(got, want) {
			t.Errorf("Search(%q).Unknown = %q, want %q", question, got, want)
		}
	}
}

func TestSearch_Unknown(t *testing.T) {
	x := made(t, []Node{def("a", "known()", "a.ts")})

	got := x.Search("Zebras, known or QUAGGA: zebra quagga?", 30, true)

	if want := []string{"Zebras", "QUAGGA"}; !slices.Equal(got.Unknown, want) {
		t.Errorf("Unknown = %q, want %q: each once, as typed, in the question's order", got.Unknown, want)
	}
	if got.Matched != 1 {
		t.Errorf("Matched = %d, want 1", got.Matched)
	}
}

func TestSearch_NothingAsked(t *testing.T) {
	x := made(t, []Node{def("a", "a()", "a.ts")})
	for _, expand := range []bool{true, false} {
		for _, question := range []string{"", "  \n\t "} {
			if got := x.Search(question, 30, expand); !reflect.DeepEqual(got, Answer{}) {
				t.Errorf("Search(%q, expand %v) = %+v, want an empty answer", question, expand, got)
			}
		}
		for _, limit := range []int{0, -1} {
			got := x.Search("a zebra a()", limit, expand)
			if len(got.Nodes) != 0 || len(got.Links) != 0 {
				t.Errorf("a limit of %d gave %v", limit, got.Nodes)
			}
			if !slices.Equal(got.Unknown, []string{"zebra"}) {
				t.Errorf("a limit of %d: Unknown = %q", limit, got.Unknown)
			}
		}
		empty := NewIndex(&Graph{}, "shop")
		if got := empty.Search("zebra", 30, expand); len(got.Nodes) != 0 || !slices.Equal(got.Unknown, []string{"zebra"}) {
			t.Errorf("an empty graph answered %+v", got)
		}
	}
}

// The score of spec 5, worked out by hand.
func TestScores_Formula(t *testing.T) {
	x := made(t, []Node{
		def("a", "zebraStripes()", "a.ts"),
		commented(def("b", "other()", "b.SQL"), "Nothing here. The zebra is in the rest."),
		commented(def("c", "quux()", "zebra/c.ts"), "Stripes come first. Nothing more."),
	}, calls(0, 1))

	found, _ := x.scores("zebra stripes, zebra!")

	// Three nodes have zebra and two have stripes, of three.
	zebra, stripes := math.Log(1+3.0/3), math.Log(1+3.0/2)
	all := zebra + stripes
	linked := 1 + 0.06*math.Log2(1+1)
	want := map[int]float64{
		0: (zebra + stripes) / all * 1 * (0.7 + 0.3*1) * linked,
		1: (0.4 * zebra) / all * (zebra / all) * 0.7 * linked * 0.6,
		2: (0.3*zebra + 0.8*stripes) / all * 1 * 0.7,
	}
	if len(found) != len(want) {
		t.Fatalf("%d nodes scored, want %d", len(found), len(want))
	}
	for _, h := range found {
		if math.Abs(h.score-want[int(h.node)]) > 1e-12 {
			t.Errorf("score of %s = %v, want %v", x.Graph().Nodes[h.node].ID, h.score, want[int(h.node)])
		}
	}
}

// Each part of the score decides one order. The node that should win has the higher ID, so that a
// part that is lost gives the other order.
func TestSearch_ScoreParts(t *testing.T) {
	for _, tt := range []struct {
		name     string
		question string
		nodes    []Node
		links    []Link
		want     []string
	}{
		{
			name: "a name over a first sentence over the rest over a path", question: "zebra stripes",
			nodes: []Node{
				def("a", "p()", "zebra/stripes.ts"),
				commented(def("b", "r()", "b.ts"), "Nothing. The zebra stripes."),
				commented(def("c", "f()", "c.ts"), "The zebra stripes. Nothing."),
				def("d", "zebraStripes()", "d.ts"),
			},
			want: []string{"d", "c", "b", "a"},
		},
		{
			name: "a rare word over a common one", question: "common rare",
			nodes: []Node{
				def("a", "common()", "a.ts"),
				def("b", "rare()", "b.ts"),
				commented(def("c", "c()", "c.ts"), "Nothing. Common."),
				commented(def("d", "d()", "d.ts"), "Nothing. Common."),
			},
			want: []string{"b", "a", "c", "d"},
		},
		{
			name: "both words over one of them in the name", question: "zebra stripes",
			nodes: []Node{
				def("a", "zebra()", "a.ts"),
				def("b", "stripes()", "b.ts"),
				commented(def("c", "c()", "c.ts"), "Nothing. Zebra stripes."),
			},
			want: []string{"c", "a", "b"},
		},
		{
			name: "a name the question covers more of", question: "zebra stripes",
			nodes: []Node{
				def("a", "zebraStripesPaintedByHand()", "a.ts"),
				def("b", "stripesOfZebra()", "b.ts"),
			},
			want: []string{"b", "a"},
		},
		{
			name: "more links", question: "zebra stripes",
			nodes: []Node{
				def("a", "zebraStripes()", "a.ts"),
				def("b", "stripesZebra()", "b.ts"),
				def("c", "c()", "c.ts"),
				def("d", "d()", "d.ts"),
			},
			links: []Link{calls(1, 2), calls(3, 1)},
			want:  []string{"b", "a"},
		},
		{
			name: "code over SQL", question: "zebra stripes",
			nodes: []Node{
				def("a", "zebraStripes", "a.Sql"),
				def("b", "stripesZebra", "b.ts"),
			},
			want: []string{"b", "a"},
		},
		{
			name: "a tie goes to the lower ID", question: "zebra stripes",
			nodes: []Node{
				def("a", "zebraStripes()", "a.ts"),
				def("b", "stripesZebra()", "b.ts"),
			},
			want: []string{"a", "b"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			x := made(t, tt.nodes, tt.links...)
			var got []string
			for _, n := range x.Search(tt.question, 30, false).Nodes {
				got = append(got, x.Graph().Nodes[n].ID)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Search(%q) = %v, want %v", tt.question, got, tt.want)
			}
		})
	}
}

func TestSearch_Starts(t *testing.T) {
	// Without links the answer is its starts. A name with more words of its own scores less.
	x := made(t, []Node{
		def("n1", "zebraStripes()", "f1.ts"),
		def("n2", "zebraStripes()", "f2.ts"), // the second of a name
		def("n3", "zebraStripesRed()", "f1.ts"),
		def("n4", "zebraStripesRedBlue()", "f1.ts"), // the third of a file
		def("n5", "zebraStripesRedBlueTan()", "f3.ts"),
		def("n6", "zebraStripesRedBlueTanPink()", "f4.ts"),
		def("n7", "zebraStripesRedBlueTanPinkGold()", "f5.ts"),
		def("n8", "zebraStripesRedBlueTanPinkGoldGray()", "f6.ts"),
		def("n9", "zebraStripesRedBlueTanPinkGoldGrayLime()", "f7.ts"), // the seventh
	})
	ids := func(a Answer) string {
		var out []string
		for _, n := range a.Nodes {
			out = append(out, x.Graph().Nodes[n].ID)
		}
		return strings.Join(out, " ")
	}

	if got, want := ids(x.Search("zebra stripes", 30, true)), "n1 n3 n5 n6 n7 n8"; got != want {
		t.Errorf("starts = %s, want %s", got, want)
	}
	if got, want := ids(x.Search("zebra stripes", 4, true)), "n1 n3 n5 n6"; got != want {
		t.Errorf("starts under a limit of 4 = %s, want %s", got, want)
	}
}

func TestSearch_ANameTypedLeads(t *testing.T) {
	x := made(t, []Node{
		def("a", "zebraStripes()", "a.ts"),
		def("b", "Cache.Get()", "b.ts"),
	})

	got := namesOf(x, x.Search("zebra stripes of Cache.Get", 30, true).Nodes)

	if want := []string{"Cache.Get()", "zebraStripes()"}; !slices.Equal(got, want) {
		t.Errorf("Search() = %v, want %v", got, want)
	}
	if got := namesOf(x, x.Search("zebra stripes of Cache.Get", 1, true).Nodes); !slices.Equal(got, []string{"Cache.Get()"}) {
		t.Errorf("a limit of 1 gave %v", got)
	}
}

func TestSearch_TypedNamesCountAmongTheSix(t *testing.T) {
	x := made(t, []Node{
		def("c1", "Cache.Get()", "f9.ts"),
		def("c2", "Cache.Get()", "f9.ts"),
		def("n1", "zebraStripes()", "f9.ts"), // its file has two of the starts already
		def("n2", "zebraStripesRed()", "f1.ts"),
		def("n3", "zebraStripesRedBlue()", "f2.ts"),
		def("n4", "zebraStripesRedBlueTan()", "f3.ts"),
		def("n5", "zebraStripesRedBlueTanPink()", "f4.ts"),
		def("n6", "zebraStripesRedBlueTanPinkGold()", "f5.ts"), // the seventh
	})

	var got []string
	for _, n := range x.Search("zebra stripes of Cache.Get", 30, true).Nodes {
		got = append(got, x.Graph().Nodes[n].ID)
	}

	if want := []string{"c1", "c2", "n2", "n3", "n4", "n5"}; !slices.Equal(got, want) {
		t.Errorf("starts = %v, want %v", got, want)
	}
}

// grown writes the IDs of an expanded answer's nodes.
func grown(x *Index, question string, limit int) string {
	var out []string
	for _, n := range x.Search(question, limit, true).Nodes {
		out = append(out, x.Graph().Nodes[n].ID)
	}
	return strings.Join(out, " ")
}

func TestSearch_Growth(t *testing.T) {
	// One node matches. Its neighbours have one link each, so only how they are linked, and which
	// way, tells them apart.
	plain := func(ids ...string) []Node {
		nodes := []Node{def("a", "zebra()", "a.ts")}
		for _, id := range ids {
			nodes = append(nodes, def(id, id+"()", id+".ts"))
		}
		return nodes
	}
	link := func(to int, relation string, guess bool) Link {
		return Link{From: 0, To: to, Relation: relation, Guess: guess}
	}

	t.Run("calls and uses pull most, then guesses, imports of a file, containment and imports of a name", func(t *testing.T) {
		x := made(t, plain("b", "c", "d", "e", "f", "g"),
			link(1, "imports", false), link(2, "contains", false), link(3, "imports_from", false),
			link(4, "calls", true), link(5, "references", false), link(6, "method", false))
		if got, want := grown(x, "zebra", 30), "a f g e d c b"; got != want {
			t.Errorf("grown = %s, want %s", got, want)
		}
	})

	t.Run("a link counts whichever way it points", func(t *testing.T) {
		x := made(t, plain("b", "c"), link(2, "calls", false), Link{From: 1, To: 0, Relation: "contains"})
		if got, want := grown(x, "zebra", 30), "a c b"; got != want {
			t.Errorf("grown = %s, want %s", got, want)
		}
	})

	t.Run("a heavily linked node pulls less", func(t *testing.T) {
		x := made(t, plain("b", "c", "d", "e"), calls(0, 1), calls(0, 2), calls(1, 3), calls(1, 4))
		// b has three links and c one, and b has the lower ID.
		if got, want := grown(x, "zebra", 2), "a c"; got != want {
			t.Errorf("grown = %s, want %s", got, want)
		}
	})

	t.Run("a node's own words count", func(t *testing.T) {
		// c is contained, which pulls less than b's call, but has a word of the question.
		nodes := plain("b")
		nodes = append(nodes, commented(def("c", "c()", "c.ts"), "Nothing. A zebra."))
		for i := range 6 { // better matches, so that c is not one of the six starts
			id := "x" + strconv.Itoa(i)
			nodes = append(nodes, def(id, "zebraStripes"+strconv.Itoa(i)+"()", id+".ts"))
		}
		x := made(t, nodes, link(1, "calls", false), link(2, "contains", false))
		got := strings.Fields(grown(x, "zebra", 30))
		if slices.Index(got, "c") > slices.Index(got, "b") {
			t.Errorf("grown = %v, want c before b", got)
		}
	})

	t.Run("a node reached passes on less than it was reached with", func(t *testing.T) {
		// b is called by the start and d by b; c is contained by the start. d's pull through b is
		// 0.6 of b's priority, which puts it behind c.
		x := made(t, plain("b", "c", "d"),
			link(1, "calls", false), link(2, "contains", false), calls(1, 3))
		if got, want := grown(x, "zebra", 30), "a b c d"; got != want {
			t.Errorf("grown = %s, want %s", got, want)
		}
	})

	t.Run("the limit ends it", func(t *testing.T) {
		x := made(t, plain("b", "c"), calls(0, 1), calls(1, 2))
		got := x.Search("zebra", 2, true)
		if len(got.Nodes) != 2 || len(got.Links) != 1 {
			t.Errorf("Search() = %+v, want two nodes and their link", got)
		}
	})
}

// Shapes that invite a cost in the square of the graph: every node has one name and every word of
// the question, and one node has every link. It holds that the answers are right on them, and that
// a name typed thousands of times copies no list of the nodes it fits, by the bytes allocated. A
// step that allocates nothing, such as a scan, is not counted.
func TestSearch_GraphMadeToBeSlow(t *testing.T) {
	const n = 20_000
	nodes := make([]Node, n)
	links := make([]Link, 0, n-1)
	for i := range nodes {
		nodes[i] = commented(def("n"+strconv.Itoa(1_000_000+i), "same()", "one.ts"), "Zebra a b c d e f g h.")
		if i > 0 {
			links = append(links, calls(0, i))
		}
	}
	x := made(t, nodes, links...)

	got := x.Search(strings.Repeat("a b c d e f g h ", 16)+"zebra same", 100, true)
	if len(got.Nodes) != 100 || len(got.Links) != 99 || got.Matched != n {
		t.Errorf("%d nodes, %d links, %d matched", len(got.Nodes), len(got.Links), got.Matched)
	}
	if got := x.Search("same", 100, false); len(got.Nodes) != 100 || got.Nodes[0] != 0 {
		t.Errorf("matches only: %d nodes", len(got.Nodes))
	}
	// A name that many share is looked up, not searched for.
	question := strings.Repeat("one.ts:same same() Same.x ", 2_000)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	answer := x.Search(question, 100, true)
	runtime.ReadMemStats(&after)
	if len(answer.Nodes) != 100 {
		t.Errorf("%d nodes", len(answer.Nodes))
	}
	if bytes := after.TotalAlloc - before.TotalAlloc; bytes > 32<<20 {
		t.Errorf("allocated %d MB, want at most 32", bytes>>20)
	}
	t.Logf("allocated %d MB", (after.TotalAlloc-before.TotalAlloc)>>20)
}

// An answer that grows through many hubs of the same neighbours meets each neighbour once for
// every hub. A node goes into the frontier again only with a higher priority; each push allocates,
// so the allocations count them.
func TestSearch_PushesANodeOnlyWhenItsPriorityRises(t *testing.T) {
	const hubs, nodes = 50, 2_000
	all := make([]Node, nodes)
	var links []Link
	for i := range all {
		id := "n" + strconv.Itoa(10_000+i)
		if i >= hubs {
			all[i] = def(id, "leaf"+strconv.Itoa(i)+"()", id+".ts")
			continue
		}
		all[i] = def(id, "hub"+strconv.Itoa(i)+"()", id+".ts")
		for to := i + 1; to < nodes; to++ {
			links = append(links, calls(i, to))
		}
	}
	x := made(t, all, links...)

	var got Answer
	allocations := testing.AllocsPerRun(1, func() { got = x.Search("hub", 100, true) })

	if len(got.Nodes) != 100 {
		t.Fatalf("%d nodes", len(got.Nodes))
	}
	// Some 100,000 links leave the nodes taken; there are 2,000 nodes to push.
	if allocations > 10_000 {
		t.Errorf("%.0f allocations, want at most 10,000", allocations)
	}
}

// What the index gives is the caller's to change: the next call gives the same again.
func TestIndex_GivesSlicesOfTheCallersOwn(t *testing.T) {
	x := sampleIndex(t)
	ask := func() []any {
		found, err := x.Find("Send")
		if err != nil {
			t.Fatal(err)
		}
		answer := x.Search("order zebra", 10, true)
		return []any{
			x.Members(0), x.Neighbours(0), x.LinksAmong(x.Members(0)), found,
			answer.Nodes, answer.Links, answer.Unknown,
		}
	}
	want := fmt.Sprint(ask())

	// A caller sorts and overwrites all it was given.
	for i, given := range ask() {
		values := reflect.ValueOf(given)
		if values.Len() == 0 {
			t.Fatalf("result %d is empty", i)
		}
		swap := reflect.Swapper(given)
		for k := range values.Len() / 2 {
			swap(k, values.Len()-1-k)
		}
		for k := range values.Len() {
			values.Index(k).SetZero()
		}
	}

	if got := fmt.Sprint(ask()); got != want {
		t.Errorf("after a caller's changes:\n%s\nwant\n%s", got, want)
	}
}

// What the package reads without a copy has no room behind it, where an append would write over
// the index.
func TestIndex_SharedSlicesHaveNoSpareRoom(t *testing.T) {
	x := sampleIndex(t)
	for n := range x.Graph().Nodes {
		if s := x.neighboursOf(n); cap(s) != len(s) {
			t.Errorf("neighboursOf(%d) has room for %d more", n, cap(s)-len(s))
		}
	}
	for g := range x.Graph().Groups {
		if s := x.membersOf(g); cap(s) != len(s) {
			t.Errorf("membersOf(%d) has room for %d more", g, cap(s)-len(s))
		}
	}
}

func TestIndex_ManyAtOnce(t *testing.T) {
	x := sampleIndex(t)
	questions := []string{"how is an order's price worked out?", "who calls SaveOrder?", "order", "OrderService.Place"}
	ask := func() []any {
		var out []any
		for _, q := range questions {
			out = append(out, x.Search(q, 10, true), x.Search(q, 10, false))
			found, err := x.Find(q)
			out = append(out, found, err)
			group, err := x.FindGroup(q)
			out = append(out, group, err)
		}
		out = append(out, x.Members(0), x.Neighbours(0), x.LinksAmong(x.Members(0)))
		return out
	}
	want := ask()

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if got := ask(); !reflect.DeepEqual(got, want) {
					t.Errorf("another answer: %v", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestIndex_LinksAndGroups(t *testing.T) {
	nodes := []Node{
		def("a", "a()", "a.ts"), def("b", "b()", "a.ts"), def("c", "c()", "a.ts"), def("d", "d()", "a.ts"),
		def("e", "e()", "a.ts"), def("f", "f()", "a.ts"),
	}
	links := []Link{
		calls(0, 1), calls(1, 2), calls(2, 3), {From: 3, To: 0, Relation: "calls", Guess: true},
		calls(3, 4), calls(3, 5), {From: 4, To: 0, Relation: "calls", Guess: true},
	}
	x := made(t, nodes, links...)
	g := x.Graph()
	g.Groups = []Group{{ID: "a", Name: "a()"}, {ID: "d", Name: "d()"}}
	g.Nodes[3].Group, g.Nodes[4].Group, g.Nodes[5].Group = 1, 1, 1
	x = NewIndex(g, "shop")

	if x.Graph() != g {
		t.Error("Graph() is another graph")
	}
	if got := []int{x.Degree(0), x.Degree(3), x.Degree(5)}; !slices.Equal(got, []int{3, 4, 1}) {
		t.Errorf("degrees = %v", got)
	}
	// b has two links inside its group and a and c one; a has three in all and c two.
	if got := x.Members(0); !slices.Equal(got, []int{1, 0, 2}) {
		t.Errorf("Members(0) = %v, want [1 0 2]", got)
	}
	if got := x.Members(1); !slices.Equal(got, []int{3, 4, 5}) {
		t.Errorf("Members(1) = %v, want [3 4 5]", got)
	}
	// The sure link first, though b has fewer links than d; then the guesses, most linked first.
	want := []Neighbour{{Node: 1, Link: 0}, {Node: 3, Link: 3}, {Node: 4, Link: 6}}
	if got := x.Neighbours(0); !slices.Equal(got, want) {
		t.Errorf("Neighbours(0) = %v, want %v", got, want)
	}
	// Then the lower ID, and a guess after every sure link.
	if got := x.Neighbours(3); !slices.Equal(got, []Neighbour{{2, 2}, {4, 4}, {5, 5}, {0, 3}}) {
		t.Errorf("Neighbours(3) = %v", got)
	}
	if got := x.LinksAmong([]int{3, 0, 2, 0, 4}); !slices.Equal(got, []int{2, 3, 4, 6}) {
		t.Errorf("LinksAmong() = %v, want [2 3 4 6]", got)
	}
	if got := x.LinksAmong(nil); len(got) != 0 {
		t.Errorf("LinksAmong(nil) = %v", got)
	}
}

func TestNewIndex_WordLimit(t *testing.T) {
	// Words are taken as the nodes give them: alpha, p and ts, then beta and gamma. That is the
	// limit of five, so delta and q are past it.
	x := newIndex(&Graph{Nodes: []Node{
		def("a", "alpha()", "p.ts"),
		commented(def("b", "beta()", "p.ts"), "Gamma delta."),
		commented(def("c", "delta()", "q.ts"), "Alphas, Delta and BETA."),
	}, Groups: []Group{{ID: "a", Name: "alpha()"}}}, "shop", 5)

	if got := x.Search("delta q", 30, true); got.Matched != 0 || !slices.Equal(got.Unknown, []string{"delta", "q"}) {
		t.Errorf("past the limit: %d matched, unknown %q; want the words unknown", got.Matched, got.Unknown)
	}
	// A word that was taken counts wherever it stands later, however it is typed there.
	for word, want := range map[string]int{"alpha": 2, "beta": 2, "gamma": 1} {
		if got := x.Search(word, 30, true); got.Matched != want || got.Unknown != nil {
			t.Errorf("Search(%q): %d matched, unknown %q; want %d", word, got.Matched, got.Unknown, want)
		}
	}
	if got := idsFound(t, x, "delta"); got != "c" {
		t.Errorf("Find(delta) = %s, want c: a name is found though its word is not indexed", got)
	}
}

func TestNewIndex_LimitsItsWords(t *testing.T) {
	var words []byte
	for i := range maxIndexedWords + 1 {
		for n := i; ; n /= 26 {
			words = append(words, byte('a'+n%26))
			if n < 26 {
				break
			}
		}
		words = append(words, "qz "...) // no ending, and no doubled letter
	}
	x := made(t, []Node{commented(def("a", "a()", "a.ts"), string(words))})

	if got := len(x.weight); got != maxIndexedWords {
		t.Errorf("%d words are indexed, want %d", got, maxIndexedWords)
	}
}
