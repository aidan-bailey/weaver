package codegraph

import (
	"reflect"
	"slices"
	"sync"
	"testing"
)

// groupPairs writes each pair by the groups' names.
func groupPairs(x *Index, pairs []GroupLink) []string {
	groups := x.Graph().Groups
	out := make([]string, len(pairs))
	for i, p := range pairs {
		out[i] = groups[p.A].Name + " " + groups[p.B].Name
	}
	return out
}

func TestOutline_Sample(t *testing.T) {
	x := sampleIndex(t)
	got := x.Outline()

	if got.Files != 9 || got.Functions != 21 || got.Definitions != 13 {
		t.Errorf("%d files, %d functions, %d definitions; want 9, 21, 13", got.Files, got.Functions, got.Definitions)
	}
	if got.Links != 66 || got.Guesses != 7 {
		t.Errorf("%d links, %d guesses; want 66, 7", got.Links, got.Guesses)
	}
	relations := []RelationCount{{"contains", 23, 0}, {"references", 14, 0}, {"calls", 11, 4}, {"method", 11, 0}}
	if len(got.Relations) != 9 || !slices.Equal(got.Relations[:4], relations) {
		t.Errorf("relations = %+v, want nine, the first %+v", got.Relations, relations)
	}
	if len(got.GroupLinks) != 11 {
		t.Fatalf("%d pairs of groups, want 11", len(got.GroupLinks))
	}
	strongest := groupPairs(x, got.GroupLinks[:1])[0]
	if got.GroupLinks[0].Links != 4 || (strongest != "OrderService OrderService.Place()" && strongest != "OrderService.Place() OrderService") {
		t.Errorf("the strongest pair is %q with %d links", strongest, got.GroupLinks[0].Links)
	}
	most := []string{"OrderService", "Order", "OrderService.Place()", "OrderStore", "OrderRepository"}
	if len(got.MostLinked) != 20 || !slices.Equal(namesOf(x, got.MostLinked[:5]), most) {
		t.Errorf("most linked = %q, want twenty, the first %q", namesOf(x, got.MostLinked), most)
	}
	for _, n := range got.MostLinked {
		if x.Graph().Nodes[n].Kind == KindFile {
			t.Errorf("the file %s is among the most linked", x.Graph().Nodes[n].Name)
		}
	}
}

// grouped is an index over five groups of hand-made nodes, two in each.
func grouped(t *testing.T) *Index {
	t.Helper()
	g := &Graph{}
	for i, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		g.Nodes = append(g.Nodes, def(name, name+"()", "a.ts"))
		g.Nodes[i].Group = i / 2
	}
	for _, name := range []string{"0", "1", "2", "3", "4"} {
		g.Groups = append(g.Groups, Group{ID: name, Name: name})
	}
	g.Links = []Link{
		calls(0, 1), // inside 0
		calls(0, 6), // 0 and 3
		calls(2, 4), // 1 and 2
		{From: 3, To: 8, Relation: "b", Guess: true}, // 1 and 4
		calls(5, 3),                     // 2 and 1
		{From: 6, To: 1, Relation: "a"}, // 3 and 0
		{From: 6, To: 7, Relation: "b"}, // inside 3
		calls(7, 2),                     // 3 and 1
		calls(8, 0),                     // 4 and 0
		{From: 9, To: 8, Relation: "a", Guess: true}, // inside 4
	}
	return NewIndex(g, "shop")
}

func TestOutline_GroupLinksAndRelations(t *testing.T) {
	x := grouped(t)
	got := x.Outline()

	// Both ways count together, and links inside a group don't count.
	pairs := []GroupLink{{0, 3, 2}, {1, 2, 2}, {0, 4, 1}, {1, 3, 1}, {1, 4, 1}}
	if !slices.Equal(got.GroupLinks, pairs) {
		t.Errorf("group links = %v, want %v", got.GroupLinks, pairs)
	}
	// Most links first, then by name.
	relations := []RelationCount{{"calls", 6, 0}, {"a", 2, 1}, {"b", 2, 1}}
	if !slices.Equal(got.Relations, relations) {
		t.Errorf("relations = %+v, want %+v", got.Relations, relations)
	}
	for group, want := range map[int][]GroupLink{
		0: {{0, 3, 2}, {0, 4, 1}},
		1: {{1, 2, 2}, {1, 3, 1}, {1, 4, 1}},
		3: {{0, 3, 2}, {1, 3, 1}},
		9: nil,
	} {
		if got := x.GroupLinks(group); !slices.Equal(got, want) {
			t.Errorf("GroupLinks(%d) = %v, want %v", group, got, want)
		}
	}
}

func TestOutline_MostLinked(t *testing.T) {
	// A file that calls everything, two nodes with a second link, and twenty more.
	nodes := []Node{def("a", "a.ts", "a.ts")}
	for _, name := range numbered("n", 24) {
		nodes = append(nodes, def(name, name+"()", "a.ts"))
	}
	var links []Link
	for i := 1; i < len(nodes); i++ {
		links = append(links, calls(0, i))
	}
	links = append(links, calls(22, 23))
	x := made(t, nodes, links...)

	want := []int{22, 23}
	for n := 1; n <= 18; n++ {
		want = append(want, n)
	}
	got := x.Outline()
	if !slices.Equal(got.MostLinked, want) {
		t.Errorf("most linked = %v, want %v", got.MostLinked, want)
	}
	if got.Files != 1 || got.Functions != 24 || got.Definitions != 0 {
		t.Errorf("%d files, %d functions, %d definitions", got.Files, got.Functions, got.Definitions)
	}
}

func TestOutline_EmptyGraph(t *testing.T) {
	x := NewIndex(&Graph{}, "shop")
	got := x.Outline()
	if got.Files != 0 || got.Links != 0 || len(got.Relations) != 0 || len(got.GroupLinks) != 0 || len(got.MostLinked) != 0 {
		t.Errorf("Outline() = %+v, want nothing", got)
	}
	if links := x.GroupLinks(0); len(links) != 0 {
		t.Errorf("GroupLinks(0) = %v", links)
	}
}

// What the outline gives is the caller's to change.
func TestOutline_GivesSlicesOfTheCallersOwn(t *testing.T) {
	x := grouped(t)
	want, wantOfOne := x.Outline(), x.GroupLinks(1)

	given, ofOne := x.Outline(), x.GroupLinks(1)
	clear(given.Relations)
	clear(given.GroupLinks)
	clear(given.MostLinked)
	clear(ofOne)

	if got := x.Outline(); !reflect.DeepEqual(got, want) {
		t.Errorf("after a caller's changes: %+v, want %+v", got, want)
	}
	if got := x.GroupLinks(1); !slices.Equal(got, wantOfOne) {
		t.Errorf("after a caller's changes: %v, want %v", got, wantOfOne)
	}
}

// The first to ask works the outline out, and many may be first at once.
func TestOutline_ManyAtOnce(t *testing.T) {
	want, wantOfOne := sampleIndex(t).Outline(), sampleIndex(t).GroupLinks(1)
	x := sampleIndex(t)

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				if got := x.GroupLinks(1); !slices.Equal(got, wantOfOne) {
					t.Errorf("GroupLinks(1) = %v", got)
				}
			}
			if got := x.Outline(); !reflect.DeepEqual(got, want) {
				t.Errorf("another outline: %+v", got)
			}
		}()
	}
	wg.Wait()
}
