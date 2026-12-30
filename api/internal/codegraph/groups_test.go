package codegraph

import (
	"bytes"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// listed writes each group as "name · place (size)", in the graph's order, and checks that each
// is named after one of its own members.
func listed(t *testing.T, g *Graph) []string {
	t.Helper()
	size := make([]int, len(g.Groups))
	namesake := make([]bool, len(g.Groups))
	for _, n := range g.Nodes {
		size[n.Group]++
		if n.ID == g.Groups[n.Group].ID && n.Name == g.Groups[n.Group].Name {
			namesake[n.Group] = true
		}
	}
	out := make([]string, len(g.Groups))
	for i, group := range g.Groups {
		if !namesake[i] {
			t.Errorf("group %d (%s) is not named after one of its members", i, group.Name)
		}
		out[i] = fmt.Sprintf("%s · %s (%d)", group.Name, group.Place, size[i])
	}
	return out
}

// member is a hand-made node of a community. A label that is the file's name makes it a file.
func member(id, label, file string, community int) map[string]any {
	n := node(id, label, file, "")
	n["community"] = community
	return n
}

// readGrouped reads a hand-made graph from the files its nodes are in.
func readGrouped(t *testing.T, nodes, links []map[string]any) *Graph {
	t.Helper()
	var files []string
	for _, n := range nodes {
		files = append(files, n["source_file"].(string))
	}
	g, err := FromGraphify(bytes.NewReader(graphJSON(t, nodes, links)), fstest.MapFS{}, files)
	if err != nil {
		t.Fatalf("FromGraphify() error = %v", err)
	}
	return g
}

// membersByGroup lists the IDs of each group's members, groups and IDs in the graph's order.
func membersByGroup(g *Graph) [][]string {
	members := make([][]string, len(g.Groups))
	for _, n := range g.Nodes {
		members[n.Group] = append(members[n.Group], n.ID)
	}
	return members
}

// idsOf writes each group as its members' IDs.
func idsOf(g *Graph) []string {
	var out []string
	for _, ids := range membersByGroup(g) {
		out = append(out, strings.Join(ids, " "))
	}
	return out
}

func TestGroups_Sample(t *testing.T) {
	want := []string{
		"PaperSender · internal/service (8)",
		"OrderService · internal/service (7)",
		"fetchOrders() · web/src/api (6)",
		"Order · internal/store (5)",
		"main() · cmd/shop (4)",
		"OrderHandler · internal/api (3)",
		"orders · internal/store (3)",
		"daily_report() · tools (3)",
		"OrderService.Place() · internal/service (2)",
		"OrderHandler.ServeHTTP() · internal/api (1)",
		"EmailSender.Send() · internal/service (1)",
	}
	if got := listed(t, readSample(t, sampleJSON(t))); !slices.Equal(got, want) {
		t.Errorf("groups = %q, want %q", got, want)
	}
}

// chain adds n nodes of a community, each linked to the next, so that they are one part.
func chain(nodes, links *[]map[string]any, prefix string, n, community int) {
	for i := range n {
		id := fmt.Sprintf("%s%02d", prefix, i)
		*nodes = append(*nodes, member(id, id, "a.ts", community))
		if i > 0 {
			*links = append(*links, link(fmt.Sprintf("%s%02d", prefix, i-1), "calls", id))
		}
	}
}

func TestGroups_APieceOfTenBecomesAGroup(t *testing.T) {
	var nodes, links []map[string]any
	// One community in three parts, and two others.
	chain(&nodes, &links, "p", 12, 0)
	chain(&nodes, &links, "q", 11, 0)
	chain(&nodes, &links, "r", 2, 0)
	chain(&nodes, &links, "x", 3, 1)
	chain(&nodes, &links, "y", 3, 2)
	links = append(links,
		// The part of 11 links elsewhere and stays, being no small part.
		link("q00", "calls", "x00"), link("q01", "calls", "x01"),
		// The two nodes link once with x and twice with y.
		link("r00", "calls", "x00"), link("r00", "calls", "y00"), link("r01", "calls", "y01"),
	)

	g := readGrouped(t, nodes, links)

	want := []string{
		"p00 p01 p02 p03 p04 p05 p06 p07 p08 p09 p10 p11",
		"q00 q01 q02 q03 q04 q05 q06 q07 q08 q09 q10",
		"r00 r01 y00 y01 y02",
		"x00 x01 x02",
	}
	if got := idsOf(g); !slices.Equal(got, want) {
		t.Errorf("groups = %q, want %q", got, want)
	}
}

func TestGroups_SmallParts(t *testing.T) {
	// A part is a chain of nodes of one community, their IDs the prefix and two digits. Parts
	// are numbered by those IDs, and one beside a larger part of its community is cut off.
	type part struct {
		prefix       string
		n, community int
	}
	large := func(community int) part { return part{fmt.Sprintf("main%d_", community), 12, community} }
	tests := []struct {
		name  string
		parts []part
		links [][2]string // between parts of different communities
		want  []string    // each group's prefixes and sizes
	}{
		{
			name:  "nine nodes are small",
			parts: []part{large(0), {"s", 9, 0}, {"z", 3, 1}},
			links: [][2]string{{"s00", "z00"}},
			want:  []string{"main0_:12", "s:9 z:3"},
		},
		{
			name:  "ten are not",
			parts: []part{large(0), {"s", 10, 0}, {"z", 3, 1}},
			links: [][2]string{{"s00", "z00"}},
			want:  []string{"main0_:12", "s:10", "z:3"},
		},
		{
			name:  "of parts of one size, the lowest keeps the group",
			parts: []part{{"b", 2, 0}, {"c", 2, 0}, large(1)},
			links: [][2]string{{"b00", "main1_00"}, {"c00", "main1_00"}},
			want:  []string{"c:2 main1_:12", "b:2"},
		},
		{
			name:  "a part without links stays a group",
			parts: []part{large(0), {"s", 1, 0}},
			want:  []string{"main0_:12", "s:1"},
		},
		{
			name:  "a tie goes to the part with the lowest node",
			parts: []part{large(0), {"s", 1, 0}, large(1), large(2)},
			links: [][2]string{{"s00", "main2_00"}, {"s00", "main1_00"}},
			want:  []string{"main1_:12 s:1", "main0_:12", "main2_:12"},
		},
		{
			// s joins t. Their links are then one each with main2 and main3, and the tie goes
			// to main2, where t alone would go to main3.
			name:  "a small part moves on with what joined it",
			parts: []part{large(0), large(1), large(2), large(3), {"s", 1, 0}, {"t", 2, 1}},
			links: [][2]string{{"s00", "t00"}, {"s00", "t01"}, {"s00", "main2_00"}, {"t00", "main3_00"}},
			want:  []string{"main2_:12 s:1 t:2", "main0_:12", "main1_:12", "main3_:12"},
		},
		{
			// t, the smaller, goes first: its tie goes to a, the lower, and both go to main3.
			// Were a first, it would go to main3 and t after it to main2.
			name:  "the smallest goes first, whatever its number",
			parts: []part{large(0), large(1), large(2), large(3), {"a", 3, 0}, {"t", 1, 1}},
			links: [][2]string{{"t00", "a00"}, {"t00", "main2_00"}, {"a01", "main3_00"}, {"a02", "main3_00"}},
			want:  []string{"a:3 main3_:12 t:1", "main0_:12", "main1_:12", "main2_:12"},
		},
		{
			// Both are of one node. s goes first: its tie goes to main3, and t then to main2.
			// Were t first, both would end in main2.
			name:  "of two parts of one size, the lower number goes first",
			parts: []part{large(0), large(1), large(2), large(3), {"s", 1, 0}, {"t", 1, 1}},
			links: [][2]string{{"s00", "t00"}, {"s00", "main3_00"}, {"t00", "main2_00"}},
			want:  []string{"main2_:12 t:1", "main3_:12 s:1", "main0_:12", "main1_:12"},
		},
		{
			// s joins a. t then has one link with them and one with b, and the tie goes to a's
			// number, which is lower than b's, though s's is higher.
			name:  "a part keeps its number when another joins it",
			parts: []part{{"a_", 12, 2}, {"b_", 12, 3}, large(0), large(1), {"t", 1, 1}, {"s", 1, 0}},
			links: [][2]string{{"s00", "a_00"}, {"s00", "a_01"}, {"s00", "main1_00"}, {"s00", "t00"}, {"t00", "b_00"}},
			want:  []string{"a_:12 s:1 t:1", "b_:12", "main0_:12", "main1_:12"},
		},
		{
			// s joins c. t then has two links with them, against one with b.
			name:  "links with two parts count together once one joins the other",
			parts: []part{{"b_", 12, 3}, {"c_", 12, 2}, large(0), large(1), {"s", 1, 0}, {"t", 1, 1}},
			links: [][2]string{{"s00", "c_00"}, {"s00", "c_01"}, {"s00", "t00"}, {"t00", "c_02"}, {"t00", "b_00"}},
			want:  []string{"c_:12 s:1 t:1", "b_:12", "main0_:12", "main1_:12"},
		},
		{
			// s has ten once t and u have joined it, and still moves at its turn.
			name:  "which parts are small is fixed at the split",
			parts: []part{large(0), large(1), large(2), {"s", 8, 0}, {"t", 1, 1}, {"u", 1, 1}},
			links: [][2]string{{"t00", "s00"}, {"u00", "s01"}, {"s02", "main2_00"}, {"s03", "main2_00"}, {"s04", "main2_00"}},
			want:  []string{"main2_:12 s:8 t:1 u:1", "main0_:12", "main1_:12"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var nodes, links []map[string]any
			for _, p := range tt.parts {
				chain(&nodes, &links, p.prefix, p.n, p.community)
			}
			for _, l := range tt.links {
				links = append(links, link(l[0], "calls", l[1]))
			}

			var got []string
			for _, ids := range membersByGroup(readGrouped(t, nodes, links)) {
				size := map[string]int{}
				for _, id := range ids {
					size[id[:len(id)-2]]++
				}
				var parts []string
				for _, prefix := range slices.Sorted(maps.Keys(size)) {
					parts = append(parts, fmt.Sprintf("%s:%d", prefix, size[prefix]))
				}
				got = append(got, strings.Join(parts, " "))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("groups = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGroups_ASmallPartThatHasGatheredOverAThousandLinksStays(t *testing.T) {
	for _, tt := range []struct {
		name          string
		gathered, own int  // the links of the parts that join, and of s itself with yet others
		through       bool // they join q, which then joins s
		joins         bool
	}{
		{name: "a thousand gathered", gathered: 1000, joins: true},
		{name: "one more", gathered: 1001},
		{name: "more than that of its own node", own: 1001, joins: true},
		// q has 503 links of its own beside the 500 it gathered, and hands on all 1,003.
		{name: "what a joiner had gathered goes with it", gathered: 500, through: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// s is cut off from main0_, the larger part of its community, and links once with
			// main1_. Each part that joins is a node with two links into s, or into q, which is
			// then two nodes, and one link more comes from a node with one.
			var nodes, links []map[string]any
			chain(&nodes, &links, "main0_", 12, 0)
			chain(&nodes, &links, "main1_", 12, 1)
			nodes = append(nodes, member("s00", "s00", "a.ts", 0))
			links = append(links, link("s00", "calls", "main1_00"))
			into := "s"
			if tt.through {
				// q is cut off from main2_ and links once with s, which is one node larger, so
				// that q has its turn first.
				into = "q"
				chain(&nodes, &links, "main2_", 12, 2)
				chain(&nodes, &links, "q", 2, 2)
				links = append(links, link("q00", "calls", "s00"))
				nodes = append(nodes, member("s01", "s01", "a.ts", 0), member("s02", "s02", "a.ts", 0))
				links = append(links, link("s00", "calls", "s01"), link("s01", "calls", "s02"))
			} else if tt.gathered > 0 {
				nodes = append(nodes, member("s01", "s01", "a.ts", 0))
				links = append(links, link("s00", "calls", "s01"))
			}
			for i := range (tt.gathered + 1) / 2 {
				id := fmt.Sprintf("j%04d", i)
				nodes = append(nodes, member(id, id, "a.ts", 1))
				links = append(links, link(id, "calls", into+"00"))
				if 2*i+1 < tt.gathered {
					links = append(links, link(id, "calls", into+"01"))
				}
			}
			for i := range tt.own {
				id := fmt.Sprintf("x%04d", i)
				nodes = append(nodes, member(id, id, "a.ts", 3+i))
				links = append(links, link("s00", "calls", id))
			}

			g := readGrouped(t, nodes, links)

			group := map[string]int{}
			for _, n := range g.Nodes {
				group[n.ID] = n.Group
			}
			if tt.gathered > 0 && group["j0000"] != group["s00"] {
				t.Fatal("the parts that should join did not end with s")
			}
			if got := group["s00"] == group["main1_00"]; got != tt.joins {
				t.Errorf("s joined main1_: %v, want %v", got, tt.joins)
			}
		})
	}
}

func TestGroups_NamedAfterAFile(t *testing.T) {
	// hub is a file linked to n definitions d1..dn, of which d1 and d2 are also linked: they
	// have two links inside the group, the others one.
	hub := func(n int) (nodes, links []map[string]any) {
		nodes = []map[string]any{member("f", "a.ts", "a.ts", 0)}
		for i := 1; i <= n; i++ {
			id := fmt.Sprintf("d%d", i)
			nodes = append(nodes, member(id, id, "a.ts", 0))
			links = append(links, link("f", "contains", id))
		}
		return nodes, append(links, link("d1", "calls", "d2"))
	}
	// out links a node with count nodes of another community, a group of its own.
	out := func(nodes, links []map[string]any, from string, count int) ([]map[string]any, []map[string]any) {
		chain(&nodes, &links, "z", 12, 1)
		for i := range count {
			links = append(links, link(from, "calls", fmt.Sprintf("z%02d", i)))
		}
		return nodes, links
	}
	// named is the name of the hub's group.
	named := func(nodes, links []map[string]any) string {
		g := readGrouped(t, nodes, links)
		file := slices.IndexFunc(g.Nodes, func(n Node) bool { return n.ID == "f" })
		return g.Groups[g.Nodes[file].Group].Name
	}

	t.Run("three times the links inside names the file", func(t *testing.T) {
		if got := named(hub(6)); got != "a.ts" {
			t.Errorf("named %q, want the file", got)
		}
	})
	t.Run("less names the definition, the lowest of a tie", func(t *testing.T) {
		if got := named(hub(5)); got != "d1" {
			t.Errorf("named %q, want d1", got)
		}
	})
	t.Run("on a tie inside, the one with more links in all", func(t *testing.T) {
		nodes, links := hub(5)
		if got := named(out(nodes, links, "d2", 1)); got != "d2" {
			t.Errorf("named %q, want d2", got)
		}
	})
	t.Run("links outside do not beat links inside", func(t *testing.T) {
		nodes, links := hub(5)
		if got := named(out(nodes, links, "d3", 4)); got != "d1" {
			t.Errorf("named %q, want d1", got)
		}
	})
	t.Run("files alone give a file's name", func(t *testing.T) {
		g := readGrouped(t,
			[]map[string]any{member("a", "a.ts", "a.ts", 0), member("b", "b.ts", "b.ts", 0), member("c", "c.ts", "c.ts", 0)},
			[]map[string]any{link("a", "imports", "b"), link("c", "imports", "b")})
		if got, want := listed(t, g), []string{"b.ts ·  (3)"}; !slices.Equal(got, want) {
			t.Errorf("groups = %q, want %q", got, want)
		}
	})
}

func TestGroups_SameNameSameFolder(t *testing.T) {
	var nodes []map[string]any
	for i, file := range []string{"x/a.ts", "x/b.ts", "y/c.ts"} {
		nodes = append(nodes, member(fmt.Sprintf("n%d", i), "Config", file, i))
	}
	want := []string{"Config · x/a.ts (1)", "Config · x/b.ts (1)", "Config · y (1)"}
	if got := listed(t, readGrouped(t, nodes, nil)); !slices.Equal(got, want) {
		t.Errorf("groups = %q, want %q", got, want)
	}
}

func TestGroups_Place(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files []string
		want  string
	}{
		{"most members", []string{"a/x.ts", "b/c/x.ts", "b/c/y.ts"}, "b/c"},
		{"a tie goes to the first by name", []string{"b/x.ts", "a/x.ts"}, "a"},
		{"the root", []string{"x.ts", "y.ts", "a/x.ts"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var nodes, links []map[string]any
			for i, file := range tt.files {
				id := fmt.Sprintf("n%d", i)
				nodes = append(nodes, member(id, id, file, 0))
				if i > 0 {
					links = append(links, link("n0", "calls", id))
				}
			}
			g := readGrouped(t, nodes, links)
			if len(g.Groups) != 1 || g.Groups[0].Place != tt.want {
				t.Errorf("groups = %+v, want one in %q", g.Groups, tt.want)
			}
		})
	}
}

// chained is a chain of n parts of one node, of two communities by turns, beside a larger part of
// each. With pendants each also has a neighbour of its own, alone in its community, which stays
// where it is.
func chained(n int, pendants bool) (*Graph, []int) {
	g := &Graph{}
	var community []int
	add := func(id string, of int) int {
		g.Nodes = append(g.Nodes, Node{ID: id, Name: id, Path: "a.ts", Kind: KindDefinition})
		community = append(community, of)
		return len(g.Nodes) - 1
	}
	join := func(from, to int) { g.Links = append(g.Links, Link{From: from, To: to, Relation: "calls"}) }
	for i := range n {
		if at := add(fmt.Sprintf("c%06d", i), i%2); i > 0 {
			join(at-1, at)
		}
	}
	for of := range 2 {
		join(add(fmt.Sprintf("l%d_0", of), of), add(fmt.Sprintf("l%d_1", of), of))
	}
	for i := range n {
		if pendants {
			join(i, add(fmt.Sprintf("p%06d", i), 2+i))
		}
	}
	return g, community
}

// gathering is n small parts that all join one, b, which a chain of n small parts then follows.
// Each of the n links twice with b and once with h, h links with two further parts, and b with
// the head of the chain. Every community has a larger part.
func gathering(n int) (*Graph, []int) {
	g := &Graph{}
	var community []int
	add := func(id string, of int) int {
		g.Nodes = append(g.Nodes, Node{ID: id, Name: id, Path: "a.ts", Kind: KindDefinition})
		community = append(community, of)
		return len(g.Nodes) - 1
	}
	join := func(from, to int, relation string) {
		g.Links = append(g.Links, Link{From: from, To: to, Relation: relation})
	}
	for i := range n {
		add(fmt.Sprintf("a%06d", i), 2)
	}
	h, b := add("b_h", 0), add("c_b", 3)
	head := len(g.Nodes)
	for i := range n {
		if at := add(fmt.Sprintf("d%06d", i), 4+i%2); i > 0 {
			join(at-1, at, "calls")
		}
	}
	var larger [8]int
	for of := range larger {
		larger[of] = add(fmt.Sprintf("e%d_0", of), of)
		join(larger[of], add(fmt.Sprintf("e%d_1", of), of), "calls")
	}
	for x := range n {
		join(x, b, "calls")
		join(x, b, "references")
		join(x, h, "calls")
	}
	join(h, larger[6], "calls")
	join(h, larger[7], "calls")
	join(b, head, "calls")
	return g, community
}

// In each shape small parts join one another in a row, so that what has joined grows. Going
// through all of it again at each turn takes the square of the row's length, and shows in what
// is allocated, which does not depend on how busy the machine is.
func TestGroups_JoiningALongChain(t *testing.T) {
	const n = 10_000
	for _, tt := range []struct {
		name            string
		shape           func() (*Graph, []int)
		groups, largest int
	}{
		// The chain has gathered too much to move about half a thousand parts along, and the
		// rest of it then joins that part.
		{"a chain", func() (*Graph, []int) { return chained(n, false) }, 3, n},
		// The same, and every pendant stays a group.
		{"each with a neighbour of its own", func() (*Graph, []int) { return chained(n, true) }, n + 3, n},
		// b has gathered too much to move when its turn comes, and the chain joins it.
		{"a chain after many that join one", func() (*Graph, []int) { return gathering(n) }, 9, 2*n + 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g, community := tt.shape()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			addGroups(g, community)
			runtime.ReadMemStats(&after)

			largest := 0
			for _, node := range g.Nodes {
				if node.Group == 0 {
					largest++
				}
			}
			if len(g.Groups) != tt.groups || largest != tt.largest {
				t.Errorf("%d groups, the largest of %d; want %d and %d", len(g.Groups), largest, tt.groups, tt.largest)
			}
			if bytes := after.TotalAlloc - before.TotalAlloc; bytes > 64<<20 {
				t.Errorf("allocated %d MB, want at most 64", bytes>>20)
			}
		})
	}
}
