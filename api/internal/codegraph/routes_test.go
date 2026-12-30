package codegraph

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// nodeNamed is the node that alone has the name.
func nodeNamed(t *testing.T, x *Index, name string) int {
	t.Helper()
	var found []int
	for n, node := range x.Graph().Nodes {
		if node.Name == name {
			found = append(found, n)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d nodes are named %q, want 1", len(found), name)
	}
	return found[0]
}

// routeNames writes each route as its nodes' names, after checking that its links join them.
func routeNames(t *testing.T, x *Index, routes []Route) []string {
	t.Helper()
	g := x.Graph()
	out := make([]string, 0, len(routes))
	for _, r := range routes {
		if len(r.Nodes) != len(r.Links)+1 {
			t.Fatalf("a route of %d nodes and %d links", len(r.Nodes), len(r.Links))
		}
		for i, l := range r.Links {
			a, b, link := r.Nodes[i], r.Nodes[i+1], g.Links[l]
			if !(link.From == a && link.To == b) && !(link.From == b && link.To == a) {
				t.Fatalf("link %d joins %d and %d, not %d and %d", l, link.From, link.To, a, b)
			}
		}
		out = append(out, strings.Join(namesOf(x, r.Nodes), " "))
	}
	return out
}

// steps writes a route with its links, each pointing the way it does in the graph.
func steps(x *Index, r Route) string {
	g := x.Graph()
	out := g.Nodes[r.Nodes[0]].Name
	for i, l := range r.Links {
		mark := "-"
		if g.Links[l].Guess {
			mark = "~"
		}
		if g.Links[l].From == r.Nodes[i] {
			out += " " + mark + g.Links[l].Relation + "> "
		} else {
			out += " <" + g.Links[l].Relation + mark + " "
		}
		out += g.Nodes[r.Nodes[i+1]].Name
	}
	return out
}

func TestRoutes_Sample(t *testing.T) {
	x := sampleIndex(t)
	between := func(from, to string) []Route {
		return x.Routes([]int{nodeNamed(t, x, from)}, []int{nodeNamed(t, x, to)})
	}

	t.Run("three routes", func(t *testing.T) {
		routes := between("OrderHandler", "OrderRepository")
		want := []string{
			"OrderHandler OrderService OrderStore OrderRepository",
			"OrderHandler NewOrderHandler() main() NewOrderRepository() OrderRepository",
			"OrderHandler OrderHandler.ServeHTTP() OrderService.Place() OrderStore.LoadOrder() Order OrderRepository",
		}
		if got := routeNames(t, x, routes); !slices.Equal(got, want) {
			t.Fatalf("routes = %q, want %q", got, want)
		}
		first := "OrderHandler -references> OrderService -references> OrderStore ~implemented_by> OrderRepository"
		if got := steps(x, routes[0]); got != first {
			t.Errorf("the first route is %q, want %q", got, first)
		}
	})

	t.Run("the direct link once", func(t *testing.T) {
		want := []string{
			"OrderService Sender",
			"OrderService NewOrderService() Sender",
			"OrderService OrderService.Place() Sender.Send() Sender",
		}
		if got := routeNames(t, x, between("OrderService", "Sender")); !slices.Equal(got, want) {
			t.Errorf("routes = %q, want %q", got, want)
		}
	})

	t.Run("no route", func(t *testing.T) {
		if got := between("OrdersPage()", "daily_report()"); len(got) != 0 {
			t.Errorf("routes = %q, want none", routeNames(t, x, got))
		}
	})

	t.Run("a node to itself", func(t *testing.T) {
		if got := between("OrderService", "OrderService"); len(got) != 0 {
			t.Errorf("routes = %q, want none", routeNames(t, x, got))
		}
	})
}

// routed is made over nodes of the given names, which are their IDs, and links in any order.
func routed(t *testing.T, names []string, links ...Link) *Index {
	t.Helper()
	nodes := make([]Node, len(names))
	for i, name := range names {
		nodes[i] = def(name, name, "a.ts")
	}
	slices.SortFunc(links, func(a, b Link) int {
		if a.From != b.From {
			return a.From - b.From
		}
		return a.To - b.To
	})
	return made(t, nodes, links...)
}

// numbered gives n names that sort in the order given.
func numbered(prefix string, n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = prefix + strconv.Itoa(1000+i)
	}
	return names
}

// chainOf links the nodes one after the other, each calling the next.
func chainOf(nodes ...int) []Link {
	var links []Link
	for i := 1; i < len(nodes); i++ {
		links = append(links, calls(nodes[i-1], nodes[i]))
	}
	return links
}

// A step of a hand-made path: its relation, whether it is a guess, and whether the link points
// back towards the start.
type step struct {
	relation       string
	guess, against bool
}

var (
	call     = step{relation: "calls"}
	contain  = step{relation: "contains"}
	imported = step{relation: "imports"}
	fromFile = step{relation: "imports_from"}
)

func (s step) guessed() step  { s.guess = true; return s }
func (s step) backward() step { s.against = true; return s }

// cheaper joins s and g by two paths of their own nodes, those of the first path with the lower
// IDs, and says which path the cheapest route takes.
func cheaper(t *testing.T, first, second []step) string {
	t.Helper()
	names := []string{"g", "s"}
	var links []Link
	for p, path := range [][]step{first, second} {
		at := 1 // s
		for i, st := range path {
			next := 0 // g
			if i < len(path)-1 {
				next = len(names)
				names = append(names, []string{"x", "y"}[p]+strconv.Itoa(i))
			}
			l := Link{From: at, To: next, Relation: st.relation, Guess: st.guess}
			if st.against {
				l.From, l.To = next, at
			}
			links = append(links, l)
			at = next
		}
	}
	x := routed(t, names, links...)
	routes := x.Routes([]int{1}, []int{0})
	if len(routes) == 0 {
		t.Fatal("no route")
	}
	switch name := x.Graph().Nodes[routes[0].Nodes[1]].Name; name[0] {
	case 'x':
		return "first"
	case 'y':
		return "second"
	default:
		t.Fatalf("the route starts by %q", name)
		return ""
	}
}

// Each case is two paths close enough in cost that a change of the cost it names turns it over.
func TestRoutes_Costs(t *testing.T) {
	for _, tt := range []struct {
		name          string
		first, second []step
		want          string
	}{
		{"containment costs more than an import", []step{contain, call}, []step{imported, call}, "second"},
		{"containment costs less than two guesses", []step{contain, call}, []step{call.guessed(), call.guessed()}, "first"},
		{"an import costs more than a call", []step{imported, call}, []step{call, call}, "second"},
		{"an import of a file costs more than a call", []step{fromFile, call}, []step{call, call}, "second"},
		{"containment costs more than an import of a file", []step{contain, call}, []step{fromFile, call}, "second"},
		{"a guess costs more than 0.3", []step{call.guessed(), call.guessed()}, []step{contain, call}, "second"},
		{"a guess costs less than 0.6", []step{call.guessed(), call.guessed()}, []step{contain, contain}, "first"},
		{"a change of direction costs less than 1.2", []step{call, call.backward()}, []step{contain, contain}, "first"},
		{"a change of direction costs more than 0.8", []step{call, call.backward()}, []step{imported, imported}, "second"},
		{"and so does the other change", []step{call.backward(), call}, []step{imported, imported}, "second"},
		{"the first step changes no direction", []step{call.backward(), call.backward()}, []step{imported, call}, "first"},
		{"nor does going on against the links", []step{imported, call}, []step{call.backward(), call.backward()}, "second"},
		// Both cost the same: the lower node is settled first, and keeps the way to g.
		{"a tie goes to the lower ID", []step{call, call}, []step{call, call}, "first"},
		// Both cost the same: the step to g against its link is settled before the one along it.
		{"a tie goes against the link first", []step{call, call}, []step{call.backward(), call.backward()}, "second"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := cheaper(t, tt.first, tt.second); got != tt.want {
				t.Errorf("the cheapest route takes the %s path, want the %s", got, tt.want)
			}
		})
	}
}

// The route through a node of d links, against one that costs 2 + an import's 0.4 + log2(3)/4.
func TestRoutes_PassingThroughANode(t *testing.T) {
	for links, want := range map[int]string{2: "s hub g", 8: "s hub g", 9: "s y g", 40: "s y g"} {
		names := append([]string{"g", "hub", "s", "y"}, numbered("z", links-2)...)
		ls := []Link{calls(2, 1), calls(1, 0), {From: 2, To: 3, Relation: "imports"}, calls(3, 0)}
		for i := 4; i < len(names); i++ {
			ls = append(ls, calls(i, 1))
		}
		x := routed(t, names, ls...)
		got := routeNames(t, x, x.Routes([]int{2}, []int{0}))
		if len(got) == 0 || got[0] != want {
			t.Errorf("through a node of %d links: routes = %q, want first %q", links, got, want)
		}
	}
}

// Neither end of a route costs anything for its links: with 16 of them it would cost 1 more.
func TestRoutes_TheEndsCostNothing(t *testing.T) {
	// The hub is 0, the plain node 1, the other end of both 2.
	for _, hubIsGoal := range []bool{true, false} {
		names := append([]string{"hub", "plain", "s"}, numbered("z", 15)...)
		ls := []Link{calls(2, 0), {From: 2, To: 1, Relation: "contains"}}
		for i := 3; i < len(names); i++ {
			ls = append(ls, calls(0, i))
		}
		x := routed(t, names, ls...)
		from, to, want := []int{2}, []int{0, 1}, "s hub"
		if !hubIsGoal {
			from, to, want = []int{0, 1}, []int{2}, "hub s"
		}
		got := routeNames(t, x, x.Routes(from, to))
		if len(got) == 0 || got[0] != want {
			t.Errorf("routes from %v to %v = %q, want first %q", from, to, got, want)
		}
	}
}

func TestRoutes_ATieBetweenGoals(t *testing.T) {
	// b is reached along its link and c against its own: the lower node comes first.
	x := routed(t, []string{"a", "b", "c"}, calls(0, 1), calls(2, 0))
	want := []string{"a b"}
	if got := routeNames(t, x, x.Routes([]int{0}, []int{2, 1})); !slices.Equal(got, want) {
		t.Errorf("routes = %q, want %q", got, want)
	}
}

func TestRoutes_EightSteps(t *testing.T) {
	x := routed(t, numbered("n", 10), chainOf(0, 1, 2, 3, 4, 5, 6, 7, 8, 9)...)

	got := x.Routes([]int{0}, []int{8})
	if len(got) != 1 || !slices.Equal(got[0].Nodes, []int{0, 1, 2, 3, 4, 5, 6, 7, 8}) || len(got[0].Links) != 8 {
		t.Errorf("eight steps: routes = %+v, want the chain", got)
	}
	if got := x.Routes([]int{0}, []int{9}); len(got) != 0 {
		t.Errorf("nine steps: routes = %+v, want none", got)
	}
	// The other way, against every link.
	if got := x.Routes([]int{8}, []int{0}); len(got) != 1 {
		t.Errorf("eight steps back: routes = %+v, want one", got)
	}
}

// A cheapest route of more than eight steps ends the search, though a shorter and dearer one is
// there: nine calls in a row cost less than five guessed containments that turn at every node.
func TestRoutes_ALongCheapestRouteEndsTheSearch(t *testing.T) {
	names := numbered("n", 15) // 0 to 9 are the chain, 10 to 14 the zigzag
	links := chainOf(0, 1, 2, 3, 4, 5, 6, 7, 8, 9)
	zigzag := []int{0, 10, 11, 12, 13, 14}
	for i := 1; i < len(zigzag); i++ {
		l := Link{From: zigzag[i-1], To: zigzag[i], Relation: "contains", Guess: true}
		if i%2 == 0 {
			l.From, l.To = l.To, l.From
		}
		links = append(links, l)
	}
	x := routed(t, names, links...)

	if got := x.Routes([]int{0}, []int{14}); len(got) != 1 || len(got[0].Links) != 5 {
		t.Fatalf("to the zigzag's end alone: routes = %+v, want its five steps", got)
	}
	if got := x.Routes([]int{0}, []int{9, 14}); len(got) != 0 {
		t.Errorf("routes = %+v, want none", got)
	}
}

func TestRoutes_LaterRoutesGoAnotherWay(t *testing.T) {
	// From s to g by a, by a and b, by c and d, by three nodes e, f, h, and by four more.
	names := []string{"a", "b", "c", "d", "e", "f", "g", "h", "s", "t", "u", "v", "w"}
	var links []Link
	for _, path := range [][]int{{8, 0, 6}, {0, 1, 6}, {8, 2, 3, 6}, {8, 4, 5, 7, 6}, {8, 9, 10, 11, 12, 6}} {
		links = append(links, chainOf(path...)...)
	}
	x := routed(t, names, links...)

	want := []string{"s a g", "s c d g", "s e f h g"}
	if got := routeNames(t, x, x.Routes([]int{8}, []int{6})); !slices.Equal(got, want) {
		t.Errorf("routes = %q, want %q: none by a again, and no fourth", got, want)
	}
}

func TestRoutes_ManyStartsAndGoals(t *testing.T) {
	// a calls c and b calls d, both directly; e is between a and d.
	x := routed(t, []string{"a", "b", "c", "d", "e"}, calls(0, 2), calls(1, 3), calls(0, 4), calls(4, 3))

	for _, tt := range []struct {
		name     string
		from, to []int
		want     []string
	}{
		// Once a route was a direct link, no later one steps from a start straight to a goal.
		{"direct links", []int{0, 1}, []int{2, 3}, []string{"a c", "a e d"}},
		{"a node in both is not a goal", []int{0, 4}, []int{4, 3}, []string{"e d"}},
		{"given twice", []int{0, 0}, []int{2, 2}, []string{"a c"}},
		{"only in both", []int{0, 2}, []int{2, 0}, nil},
		{"from nothing", nil, []int{2}, nil},
		{"to nothing", []int{0}, []int{}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := routeNames(t, x, x.Routes(tt.from, tt.to)); !slices.Equal(got, tt.want) {
				t.Errorf("Routes(%v, %v) = %q, want %q", tt.from, tt.to, got, tt.want)
			}
		})
	}
	if got := NewIndex(&Graph{}, "shop").Routes(nil, nil); len(got) != 0 {
		t.Errorf("an empty graph gave %+v", got)
	}
}

// A search keeps something for each node and nothing for each link: every node of this graph
// calls every later one.
func TestRoutes_NothingPerLink(t *testing.T) {
	const nodes = 200
	var links []Link
	for a := range nodes {
		for b := a + 1; b < nodes; b++ {
			links = append(links, calls(a, b))
		}
	}
	x := routed(t, numbered("n", nodes), links...)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := x.Routes([]int{0}, []int{nodes - 1})
	runtime.ReadMemStats(&after)
	if len(got) != 3 {
		t.Fatalf("%d routes, want 3", len(got))
	}
	// 19,900 links: eight bytes for each would be 160 kB.
	if bytes := after.TotalAlloc - before.TotalAlloc; bytes > 64<<10 {
		t.Errorf("allocated %d bytes, want at most 64 kB", bytes)
	}
}
