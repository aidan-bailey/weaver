package codegraph

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestNamedIn(t *testing.T) {
	nodes := []Node{
		def("a", "OrderService.Place()", "internal/orders.go"),
		def("b", "SaveOrder()", "internal/store.go"),
		def("c", "save_all", "internal/store.go"),
		def("d", "plain()", "internal/store.go"),
		def("orders.go", "orders.go", "internal/orders.go"),
		def("z_an_id", "thing", "internal/store.go"),
	}
	// Eleven of a name are too many to lead.
	for i := range 11 {
		nodes = append(nodes, def("zz"+strconv.Itoa(10+i), "tooMany()", "many.ts"))
	}
	x := made(t, nodes)
	for question, want := range map[string]string{
		// A whole question that is a name, in any case.
		"plain":              "d",
		"PLACE":              "a",
		"internal/orders.go": "orders.go",
		"toomany":            "",
		// A word that looks like a name, in the case the graph has it.
		"why OrderService.Place?":              "a",
		"why `OrderService.Place()`?":          "a",
		"why (OrderService.Place()) fails":     "a",
		"why (see OrderService.Place()) now":   "a",
		"why [`SaveOrder`], then":              "b",
		"why \"SaveOrder's\" result":           "b",
		"why “SaveOrder”’s result":             "b",
		"is save_all used":                     "c",
		"is internal/orders.go:Place used":     "a",
		"is z_an_id used":                      "z_an_id",
		"run plain() now":                      "d",
		"SaveOrder and save_all and SaveOrder": "b c",
		// Not one that only reads as a word, or has another case, or fits too many.
		"why is it plain":     "",
		"why saveOrder fails": "",
		"why Plain fails":     "",
		"why tooMany fails":   "",
	} {
		var got []string
		for _, n := range x.namedIn(question, 30) {
			got = append(got, x.Graph().Nodes[n].ID)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("namedIn(%q) = %v, want %q", question, got, want)
		}
	}
}

// Of a name that fits more nodes than there are starts, the most linked lead.
func TestSearch_ATypedNameOfMany(t *testing.T) {
	// Eight nodes of one name, with 0, 0, 1, 1, 2, 2, 3 and 3 links.
	var nodes []Node
	for i := 1; i <= 8; i++ {
		nodes = append(nodes, def("n"+strconv.Itoa(i), "sendAll()", "f"+strconv.Itoa(i)+".ts"))
	}
	nodes = append(nodes, def("o1", "one()", "o.ts"), def("o2", "two()", "o.ts"), def("o3", "three()", "o.ts"))
	var links []Link
	for i := 2; i < 8; i++ {
		for k := range i / 2 {
			links = append(links, calls(i, 8+k))
		}
	}
	x := made(t, nodes, links...)
	ids := func(nodes []int) string {
		var out []string
		for _, n := range nodes {
			out = append(out, x.Graph().Nodes[n].ID)
		}
		return strings.Join(out, " ")
	}

	// The whole question in its own case and in another, and a word of one.
	for _, question := range []string{"sendAll", "SENDALL", "why sendAll?"} {
		got := x.Search(question, 30, true).Nodes
		if want := "n7 n8 n5 n6 n3 n4"; ids(got[:min(6, len(got))]) != want {
			t.Errorf("Search(%q) starts %s, want %s", question, ids(got[:min(6, len(got))]), want)
		}
		if got := x.Search(question, 2, true).Nodes; ids(got) != "n7 n8" {
			t.Errorf("Search(%q) under a limit of 2 = %s, want n7 n8", question, ids(got))
		}
	}
	// Find still gives them by ID.
	found, err := x.Find("sendAll")
	if err != nil || !slices.IsSorted(found) || len(found) != 8 {
		t.Errorf("Find() = %s, %v", ids(found), err)
	}
}
