package codegraph

import (
	"cmp"
	"math"
	"slices"
)

// What a step of a route costs, whichever way its link points.
const (
	callCost    = 1.0 // and of every relation that has no cost of its own
	containCost = 1.6
	importCost  = 1.4
	guessCost   = 0.4 // on top
	// A change of direction costs more, because "one function uses both" says less than a chain
	// does.
	turnCost = 1.0
	// Passing through a node costs log2(1 + its links) over this, which keeps routes out of
	// helpers that everything calls.
	passDivisor = 4
)

const (
	maxRoutes = 3
	maxSteps  = 8 // longer routes connected things only by accident
)

// Route is a way from one node to another: Links[i] joins Nodes[i] and Nodes[i+1].
type Route struct{ Nodes, Links []int }

// Routes gives at most three routes from a node of from to a node of to, the cheapest first,
// whichever way their links point. A node that is in both is only in from. A later route avoids
// every middle node of the earlier ones, and, once a route was a single link, every link that
// leads straight from a node of from to one of to. When the cheapest way left has more than
// eight steps, there are no more routes.
func (x *Index) Routes(from, to []int) []Route {
	s := search{x: x, from: from, marks: make([]mark, len(x.g.Nodes))}
	for _, n := range from {
		s.marks[n] = isStart
	}
	goals := false
	for _, n := range to {
		if s.marks[n] != isStart {
			s.marks[n] = isGoal
			goals = true
		}
	}
	if len(from) == 0 || !goals {
		return nil
	}

	s.states = make([]state, 2*len(x.g.Nodes))
	var routes []Route
	for len(routes) < maxRoutes {
		r, ok := s.cheapest()
		if !ok {
			break
		}
		routes = append(routes, r)
		for _, n := range r.Nodes[1 : len(r.Nodes)-1] {
			s.marks[n] = avoided
		}
		s.noDirect = s.noDirect || len(r.Links) == 1
	}
	return routes
}

// mark says what a node is to a search.
type mark uint8

const (
	isStart mark = 1 + iota
	isGoal
	avoided // a middle node of an earlier route
)

// A search goes over states: a node, and whether the step that reached it was along its link or
// against it. A node's two states are 2*node, against, and 2*node+1, along, so that the order of
// states is the order of ties: the lower node, then against. A start has no step before it, and
// stands in its node's first state. No step leads to a start, since a way through one costs more
// than the way from it.
type state struct {
	cost   float64
	from   int32 // the state before plus 1; unreached and atStart are no state
	queued int32 // its place in the queue plus 1, or 0
}

const (
	unreached = 0
	atStart   = -1
)

type search struct {
	x        *Index
	from     []int
	marks    []mark  // by node
	states   []state // two for each node
	queue    []int32 // a heap of the states reached and not settled, the next at its top
	noDirect bool
}

// cheapest finds the cheapest route under the marks. It fails when there is none of at most
// maxSteps.
func (s *search) cheapest() (Route, bool) {
	clear(s.states)
	s.queue = s.queue[:0]
	for _, n := range s.from {
		if at := int32(2 * n); s.states[at].from == unreached {
			s.states[at].from = atStart
			s.enqueue(at)
		}
	}
	for len(s.queue) > 0 {
		at := s.dequeue()
		if s.marks[at/2] == isGoal {
			return s.routeTo(at)
		}
		s.expand(at)
	}
	return Route{}, false
}

// expand takes every step from a state, keeping the first way found to each state at its lowest
// cost.
func (s *search) expand(at int32) {
	here, node := s.states[at], int(at/2)
	start := here.from == atStart
	for _, nb := range s.x.neighboursOf(node) {
		m := s.marks[nb.Node]
		if m == isStart || m == avoided || (m == isGoal && start && s.noDirect) {
			continue
		}
		link := &s.x.g.Links[nb.Link]
		next := int32(2 * nb.Node)
		if link.From == node {
			next++ // along the link
		}

		// The order of these sums decides which of two routes of equal cost wins.
		cost := here.cost
		switch link.Relation {
		case relContains:
			cost += containCost
		case relImports, relImportsFrom:
			cost += importCost
		default:
			cost += callCost
		}
		if link.Guess {
			cost += guessCost
		}
		to := &s.states[next]
		// What is still to add is never negative, so most links end here, before a logarithm.
		if to.from != unreached && cost >= to.cost {
			continue
		}
		more := 0.0
		if m != isGoal {
			more = math.Log2(float64(1+s.x.Degree(nb.Node))) / passDivisor
		}
		if !start && at%2 != next%2 {
			more += turnCost
		}
		cost += more

		switch {
		case to.from == unreached:
			to.cost, to.from = cost, at+1
			s.enqueue(next)
		case cost < to.cost: // then it is still queued: what is settled costs no more than here
			to.cost, to.from = cost, at+1
			s.up(int(to.queued) - 1)
		}
	}
}

// routeTo follows the way back from a state, if it has at most maxSteps.
func (s *search) routeTo(end int32) (Route, bool) {
	steps := 0
	for at := end; s.states[at].from != atStart; at = s.states[at].from - 1 {
		if steps++; steps > maxSteps {
			return Route{}, false
		}
	}
	r := Route{Nodes: make([]int, steps+1), Links: make([]int, steps)}
	at := end
	for i := steps; i > 0; i-- {
		before := s.states[at].from - 1
		from, to := int(before/2), int(at/2)
		r.Nodes[i] = to
		if at%2 == 0 { // against the link
			from, to = to, from
		}
		r.Links[i-1] = s.x.linkBetween(from, to)
		at = before
	}
	r.Nodes[0] = int(at / 2)
	return r, true
}

// linkBetween is the index of the link from one node to another, which there must be.
func (x *Index) linkBetween(from, to int) int {
	first := x.outFrom[from]
	i, _ := slices.BinarySearchFunc(x.g.Links[first:x.outFrom[from+1]], to, func(l Link, to int) int {
		return cmp.Compare(l.To, to)
	})
	return first + i
}

// The queue is a binary heap that knows where each of its states is, so that it holds a state
// once however many links lead there.

// before reports whether state a is settled before state b.
func (s *search) before(a, b int32) bool {
	return s.states[a].cost < s.states[b].cost || s.states[a].cost == s.states[b].cost && a < b
}

func (s *search) put(i int, at int32) {
	s.queue[i] = at
	s.states[at].queued = int32(i + 1)
}

func (s *search) enqueue(at int32) {
	s.queue = append(s.queue, at)
	s.up(len(s.queue) - 1)
}

// up moves the state at i towards the top, to where it belongs.
func (s *search) up(i int) {
	at := s.queue[i]
	for i > 0 {
		parent := (i - 1) / 2
		if !s.before(at, s.queue[parent]) {
			break
		}
		s.put(i, s.queue[parent])
		i = parent
	}
	s.put(i, at)
}

// dequeue takes the state at the top.
func (s *search) dequeue() int32 {
	top, size := s.queue[0], len(s.queue)-1
	last := s.queue[size]
	s.queue = s.queue[:size]
	s.states[top].queued = 0
	if size == 0 {
		return top
	}
	i := 0
	for child := 1; child < size; child = 2*i + 1 {
		if child+1 < size && s.before(s.queue[child+1], s.queue[child]) {
			child++
		}
		if !s.before(s.queue[child], last) {
			break
		}
		s.put(i, s.queue[child])
		i = child
	}
	s.put(i, last)
	return top
}
