package codegraph

import (
	"math"
	"math/rand/v2"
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

// The costs of design section 5, written out here so that the reference takes none from the code
// it checks.
func priceOf(l Link) float64 {
	price := 1.0
	switch l.Relation {
	case "contains":
		price = 1.6
	case "imports", "imports_from":
		price = 1.4
	}
	if l.Guess {
		price += 0.4
	}
	return price
}

func passing(x *Index, node int) float64 { return math.Log2(float64(1+x.Degree(node))) / 4 }

// Two sums of the same costs in another order differ by less than this.
const sameCost = 1e-9

// way is the cheapest way to somewhere: its cost, and the fewest and the most steps of the ways
// that cost that much.
type way struct {
	cost         float64
	fewest, most int
}

var noWay = way{cost: math.Inf(1)}

// offer keeps the cheaper of the two, and says whether that changed anything.
func (w *way) offer(o way) bool {
	switch {
	case o.cost < w.cost-sameCost:
		*w = o
		return true
	case o.cost > w.cost+sameCost || (o.fewest >= w.fewest && o.most <= w.most):
		return false
	}
	w.fewest, w.most = min(w.fewest, o.fewest), max(w.most, o.most)
	return true
}

// routeRules is what a route must keep to: where it starts and ends, and what the routes before
// it have taken away.
type routeRules struct {
	from, goal, avoid map[int]bool
	noDirect          bool
}

// cheapestWay finds the cheapest way under the rules with no queue: every link is taken both ways,
// from every state, until nothing gets cheaper. A state is a node and the direction of the step
// that reached it: against its link, along it, or, for a start, neither.
func cheapestWay(x *Index, rules routeRules) way {
	const against, along, atStart = 0, 1, 2
	states := make([][3]way, len(x.Graph().Nodes))
	for n := range states {
		states[n] = [3]way{noWay, noWay, noWay}
		if rules.from[n] {
			states[n][atStart] = way{}
		}
	}
	changed := true
	step := func(l Link, a, b, direction int) {
		if rules.from[b] || rules.avoid[b] || rules.goal[a] {
			return
		}
		for before, here := range states[a] {
			if math.IsInf(here.cost, 1) || (before == atStart && rules.goal[b] && rules.noDirect) {
				continue
			}
			cost := here.cost + priceOf(l)
			if !rules.goal[b] {
				cost += passing(x, b)
			}
			if before != atStart && before != direction {
				cost++
			}
			if states[b][direction].offer(way{cost, here.fewest + 1, here.most + 1}) {
				changed = true
			}
		}
	}
	for changed {
		changed = false
		for _, l := range x.Graph().Links {
			step(l, l.From, l.To, along)
			step(l, l.To, l.From, against)
		}
	}
	best := noWay
	for n := range rules.goal {
		best.offer(states[n][against])
		best.offer(states[n][along])
	}
	return best
}

// costOf is what a route costs, after checking that it keeps to the rules.
func costOf(t *testing.T, x *Index, r Route, rules routeRules) float64 {
	t.Helper()
	steps := len(r.Links)
	if steps < 1 || steps > 8 || len(r.Nodes) != steps+1 || (steps == 1 && rules.noDirect) ||
		!rules.from[r.Nodes[0]] || !rules.goal[r.Nodes[steps]] {
		t.Fatalf("no route: %+v", r)
	}
	cost, direction := 0.0, false
	for i, at := range r.Links {
		a, b, l := r.Nodes[i], r.Nodes[i+1], x.Graph().Links[at]
		along := l.From == a && l.To == b
		if !along && !(l.From == b && l.To == a) {
			t.Fatalf("link %d does not join %d and %d: %+v", at, a, b, r)
		}
		if i < steps-1 {
			if rules.from[b] || rules.goal[b] || rules.avoid[b] {
				t.Fatalf("node %d may not be in the middle of %+v", b, r)
			}
			cost += passing(x, b)
		}
		cost += priceOf(l)
		if i > 0 && along != direction {
			cost++
		}
		direction = along
	}
	return cost
}

// randomRoutes is a graph made from the seed, and nodes to find routes between. Every fourth is
// long and thin, where the cheapest way is often more than eight steps.
func randomRoutes(t *testing.T, seed uint64) (x *Index, from, to []int) {
	t.Helper()
	rnd := rand.New(rand.NewPCG(seed, 2079))
	n := 30 + rnd.IntN(31)
	relations := []string{"calls", "contains", "imports", "imports_from", "references"}
	var links []Link
	linked := make(map[[2]int]bool)
	add := func(a, b int) {
		if a == b || linked[[2]int{min(a, b), max(a, b)}] {
			return
		}
		linked[[2]int{min(a, b), max(a, b)}] = true
		if rnd.IntN(2) == 0 {
			a, b = b, a
		}
		links = append(links, Link{From: a, To: b, Relation: relations[rnd.IntN(len(relations))], Guess: rnd.IntN(4) == 0})
	}
	if seed%4 == 0 {
		for i := 1; i < n; i++ {
			add(i-1-rnd.IntN(min(i, 2)), i)
		}
		for range n / 8 {
			add(rnd.IntN(n), rnd.IntN(n))
		}
	} else {
		for range n * (1 + rnd.IntN(4)) {
			add(rnd.IntN(n), rnd.IntN(n))
		}
	}
	for range 1 + rnd.IntN(3) {
		from = append(from, rnd.IntN(n))
	}
	for range 1 + rnd.IntN(3) {
		to = append(to, rnd.IntN(n))
	}
	return routed(t, numbered("n", n), links...), from, to
}

// Each route costs what the cheapest way costs that a search without a queue finds, under the
// same rules, and there are no fewer routes than it finds.
func TestRoutes_AgainstASearchWithoutAQueue(t *testing.T) {
	// How often the graphs reach each rule, so that they cannot stop reaching one unnoticed.
	var three, afterADirectLink, tooLong, none int
	for seed := range uint64(2000) {
		t.Run("seed "+strconv.FormatUint(seed, 10), func(t *testing.T) {
			x, from, to := randomRoutes(t, seed)
			rules := routeRules{from: map[int]bool{}, goal: map[int]bool{}, avoid: map[int]bool{}}
			for _, n := range from {
				rules.from[n] = true
			}
			for _, n := range to {
				if !rules.from[n] {
					rules.goal[n] = true
				}
			}

			routes := x.Routes(from, to)
			if len(routes) > 3 {
				t.Fatalf("%d routes from %v to %v", len(routes), from, to)
			}
			for i, r := range routes {
				cost, want := costOf(t, x, r, rules), cheapestWay(x, rules)
				if math.Abs(cost-want.cost) > sameCost {
					t.Fatalf("route %d from %v to %v is %v and costs %v; the cheapest way costs %v",
						i+1, from, to, r.Nodes, cost, want.cost)
				}
				for _, n := range r.Nodes[1 : len(r.Nodes)-1] {
					rules.avoid[n] = true
				}
				if rules.noDirect {
					afterADirectLink++
				}
				rules.noDirect = rules.noDirect || len(r.Links) == 1
			}
			if len(routes) == 3 {
				three++
				return
			}
			// When ways of eight steps and of more cost the same, the tie rules say which is taken,
			// and either answer is right here.
			switch left := cheapestWay(x, rules); {
			case math.IsInf(left.cost, 1):
				none++
			case left.most <= 8:
				t.Fatalf("%d routes from %v to %v; there is another of %d steps", len(routes), from, to, left.most)
			default:
				tooLong++
			}
		})
	}
	if three == 0 || afterADirectLink == 0 || tooLong == 0 || none == 0 {
		t.Errorf("the graphs gave three routes %d times, a route after a direct link %d, a way too long %d and none %d; want each",
			three, afterADirectLink, tooLong, none)
	}
}

// A search keeps something for each node and nothing for each link, and holds a state once
// however often its cost gets better. Every one of 200 targets calls every later one, and 18
// sources, all as cheap to reach as each other, lead to every target, each cheaper than the one
// before: a target's cost gets better eight times in each direction.
func TestRoutes_NothingPerLink(t *testing.T) {
	const start, sources, targets = 0, 18, 200
	// The sources of one half call the targets, those of the other half are called by them. The
	// first four of a half are reached the other way round from how they lead on, which costs a
	// change of direction. So the steps cost 3, 2.8, 2.6, 2.4 and then 2, 1.8, 1.6, 1.4, 1.
	steps := []Link{
		{Relation: "contains", Guess: true}, {Relation: "imports", Guess: true}, {Relation: "contains"}, {Relation: "imports"},
		{Relation: "contains", Guess: true}, {Relation: "imports", Guess: true}, {Relation: "contains"}, {Relation: "imports"},
		{Relation: "calls"},
	}
	var links []Link
	for i := range sources {
		source, called, turns := 1+i, i >= len(steps), i%len(steps) < 4
		if called == turns { // reached along the link from the start
			links = append(links, calls(start, source))
		} else {
			links = append(links, calls(source, start))
		}
		for target := 1 + sources; target <= sources+targets; target++ {
			l := steps[i%len(steps)]
			l.From, l.To = source, target
			if called {
				l.From, l.To = target, source
			}
			links = append(links, l)
		}
	}
	for a := 1 + sources; a <= sources+targets; a++ {
		for b := a + 1; b <= sources+targets; b++ {
			links = append(links, calls(a, b))
		}
	}
	const nodes = 1 + sources + targets
	x := routed(t, numbered("n", nodes), links...)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := x.Routes([]int{start}, []int{nodes - 1})
	runtime.ReadMemStats(&after)
	if len(got) != 3 {
		t.Fatalf("%d routes, want 3", len(got))
	}
	// Two states and a mark for a node, and a queue of them, come to some 50 bytes. A queue that
	// takes a state again at each improvement would hold nine times as many, and 23,000 links of
	// eight bytes each would be 180 kB.
	if bytes := after.TotalAlloc - before.TotalAlloc; bytes > 100*nodes {
		t.Errorf("allocated %d bytes for %d nodes, want at most %d", bytes, nodes, 100*nodes)
	}
}
