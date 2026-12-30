package codegraph

import (
	"cmp"
	"slices"
)

// An outline names this many of the most linked functions and definitions.
const maxMostLinked = 20

// RelationCount is how many links are of one relation, and how many of those are guesses.
type RelationCount struct {
	Relation       string
	Links, Guesses int
}

// GroupLink is how many links join two groups, whichever way they point. A and B are indexes
// into Graph.Groups, A the lower.
type GroupLink struct{ A, B, Links int }

// Outline is a graph as a whole.
type Outline struct {
	Files, Functions, Definitions int // nodes by kind
	Links, Guesses                int
	Relations                     []RelationCount // most first, then by name
	GroupLinks                    []GroupLink     // every pair that links, most first, then A, then B
	// The twenty most linked functions and definitions. A file's links mostly say how much it
	// holds, so files are not among them.
	MostLinked []int
}

// Outline gives the graph's outline, which is worked out at the first asking.
func (x *Index) Outline() Outline {
	o := x.outline()
	o.Relations = slices.Clone(o.Relations)
	o.GroupLinks = slices.Clone(o.GroupLinks)
	o.MostLinked = slices.Clone(o.MostLinked)
	return o
}

// GroupLinks lists the pairs that a group is one of, most links first, then A, then B.
func (x *Index) GroupLinks(group int) []GroupLink {
	var own []GroupLink
	for _, pair := range x.outline().GroupLinks {
		if pair.A == group || pair.B == group {
			own = append(own, pair)
		}
	}
	return own
}

func (x *Index) countOutline() Outline {
	o := Outline{Links: len(x.g.Links)}
	for _, n := range x.g.Nodes {
		switch n.Kind {
		case KindFile:
			o.Files++
		case KindFunction:
			o.Functions++
		default:
			o.Definitions++
		}
	}

	at := make(map[string]int) // a relation -> its place in Relations
	// The pair of each link between two groups, the lower group in the upper half.
	between := make([]uint64, 0, len(x.g.Links))
	for _, l := range x.g.Links {
		i, ok := at[l.Relation]
		if !ok {
			i = len(o.Relations)
			at[l.Relation] = i
			o.Relations = append(o.Relations, RelationCount{Relation: l.Relation})
		}
		o.Relations[i].Links++
		if l.Guess {
			o.Relations[i].Guesses++
			o.Guesses++
		}
		if a, b := x.g.Nodes[l.From].Group, x.g.Nodes[l.To].Group; a != b {
			between = append(between, uint64(min(a, b))<<32|uint64(max(a, b)))
		}
	}
	slices.SortFunc(o.Relations, func(a, b RelationCount) int {
		return cmp.Or(cmp.Compare(b.Links, a.Links), cmp.Compare(a.Relation, b.Relation))
	})
	o.GroupLinks = countPairs(between)

	for _, n := range x.ranked {
		if len(o.MostLinked) == maxMostLinked {
			break
		}
		if x.g.Nodes[n].Kind != KindFile {
			o.MostLinked = append(o.MostLinked, n)
		}
	}
	return o
}

// countPairs counts each pair of between, which it sorts, and orders them as an outline does.
func countPairs(between []uint64) []GroupLink {
	slices.Sort(between)
	distinct := 0
	for i := range between {
		if i == 0 || between[i] != between[i-1] {
			distinct++
		}
	}
	pairs := make([]GroupLink, 0, distinct)
	for i, key := range between {
		if i == 0 || key != between[i-1] {
			pairs = append(pairs, GroupLink{A: int(key >> 32), B: int(uint32(key))})
		}
		pairs[len(pairs)-1].Links++
	}
	slices.SortFunc(pairs, func(a, b GroupLink) int {
		return cmp.Or(cmp.Compare(b.Links, a.Links), cmp.Compare(a.A, b.A), cmp.Compare(a.B, b.B))
	})
	return pairs
}
