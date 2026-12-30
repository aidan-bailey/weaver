package codegraph

import (
	"cmp"
	"slices"
	"strings"
)

// A part cut off from the rest of its community is a group of its own from this many nodes.
const minGroupNodes = 10

// A file names a group only when it has this many times the links inside it of the group's best
// function or definition.
const fileNameLead = 3

// A small part that by its turn links with more other parts than this stays a group. It bounds
// the work on a graph made to stall the joining, each turn taking that many steps at most, and a
// part that so much hangs on is no loose end.
const maxJoinNeighbours = 1000

// addGroups fills g.Groups and each node's Group from graphify's community of each node, by the
// node's index.
//
// graphify groups before the corrections, so a community that held together through a link that
// was dropped is in pieces.
func addGroups(g *Graph, community []int) {
	near := make([][]int, len(g.Nodes))
	for _, l := range g.Links {
		near[l.From] = append(near[l.From], l.To)
		near[l.To] = append(near[l.To], l.From)
	}
	part, parts := split(community, near)
	joinSmallParts(community, near, part, parts)
	nameGroups(g, near, part, len(parts))
}

// split cuts each community into the parts that its own links hold together, numbered by their
// lowest node. It returns each node's part and each part's nodes.
func split(community []int, near [][]int) (part []int, parts [][]int) {
	part = make([]int, len(community))
	for i := range part {
		part[i] = -1
	}
	for start := range community {
		if part[start] >= 0 {
			continue
		}
		k := len(parts)
		part[start] = k
		nodes := []int{start}
		for i := 0; i < len(nodes); i++ { // nodes grows while it is walked
			for _, m := range near[nodes[i]] {
				if part[m] < 0 && community[m] == community[start] {
					part[m] = k
					nodes = append(nodes, m)
				}
			}
		}
		parts = append(parts, nodes)
	}
	return part, parts
}

// joinSmallParts moves every small part that is not its community's largest to the group or part
// it has the most links with, by changing part. parts holds each part's nodes as split.
func joinSmallParts(community []int, near [][]int, part []int, parts [][]int) {
	largest := make(map[int]int) // community -> its largest part, the lowest number on a tie
	for k, nodes := range parts {
		c := community[nodes[0]]
		if l, ok := largest[c]; !ok || len(nodes) > len(parts[l]) {
			largest[c] = k
		}
	}
	// Which parts are small, and their order, is fixed here, before any of them has moved.
	var small []int
	for k, nodes := range parts {
		if len(nodes) < minGroupNodes && largest[community[nodes[0]]] != k {
			small = append(small, k)
		}
	}
	slices.SortStableFunc(small, func(a, b int) int { return cmp.Compare(len(parts[a]), len(parts[b])) })

	between := newPartLinks(near, part, len(parts))
	joined := make([]int, len(parts)) // part -> the one it joined, or itself
	for k := range joined {
		joined[k] = k
	}
	for _, k := range small {
		if to, ok := between.join(k); ok {
			joined[k] = to
		}
	}
	for n, k := range part {
		for joined[k] != k {
			joined[k] = joined[joined[k]] // shortens the way for the next
			k = joined[k]
		}
		part[n] = k
	}
}

// partLinks counts the links between parts while small ones join others. A part is kept in a
// slot: when two join, the slot with more neighbours stays and takes the number of the part
// joined, so only the other's neighbours are gone through.
type partLinks struct {
	slot   []int         // part number -> its slot
	number []int         // slot -> the number of its part
	with   []map[int]int // slot -> another slot -> the links between them
}

func newPartLinks(near [][]int, part []int, parts int) *partLinks {
	p := &partLinks{slot: make([]int, parts), number: make([]int, parts), with: make([]map[int]int, parts)}
	for k := range parts {
		p.slot[k], p.number[k] = k, k
	}
	for n, others := range near {
		for _, m := range others {
			if a, b := part[n], part[m]; a != b {
				if p.with[a] == nil {
					p.with[a] = make(map[int]int)
				}
				p.with[a][b]++
			}
		}
	}
	return p
}

// join moves the part numbered k to the one it has the most links with, the lowest number on a
// tie, and returns that number. A part without links stays, and so does one that links with
// more than maxJoinNeighbours others.
func (p *partLinks) join(k int) (int, bool) {
	from := p.slot[k]
	if len(p.with[from]) == 0 || len(p.with[from]) > maxJoinNeighbours {
		return 0, false
	}
	into, most := 0, 0 // the order of the map does not matter: a tie goes to the lower number
	for other, n := range p.with[from] {
		if n > most || n == most && p.number[other] < p.number[into] {
			into, most = other, n
		}
	}
	to := p.number[into]

	stays, goes := into, from
	if len(p.with[from]) > len(p.with[into]) {
		stays, goes = from, into
	}
	delete(p.with[stays], goes)
	p.number[stays], p.slot[to] = to, stays
	for other, n := range p.with[goes] {
		if other == stays {
			continue
		}
		delete(p.with[other], goes)
		p.with[stays][other] += n
		p.with[other][stays] += n
	}
	p.with[goes] = nil
	return to, true
}

// nameGroups makes a group of each of the count parts that still has nodes, the largest first.
func nameGroups(g *Graph, near [][]int, part []int, count int) {
	parts := make([][]int, count)
	for n, k := range part {
		parts[k] = append(parts[k], n)
	}
	inside := make([]int, len(g.Nodes)) // a node's links to its own group
	for _, l := range g.Links {
		if part[l.From] == part[l.To] {
			inside[l.From]++
			inside[l.To]++
		}
	}
	// best orders the members of a group as its name is chosen: the most links inside, then the
	// most in all, then the lowest ID, which is the lowest index.
	best := func(a, b int) int {
		return cmp.Or(cmp.Compare(inside[b], inside[a]), cmp.Compare(len(near[b]), len(near[a])), cmp.Compare(a, b))
	}

	type group struct {
		nodes    []int
		namesake int // the member it is named after
		place    string
	}
	var groups []group
	for _, nodes := range parts {
		if len(nodes) == 0 {
			continue
		}
		file, other := -1, -1 // the best file, and the best function or definition
		folders := make(map[string]int)
		for _, n := range nodes {
			folders[folderOf(g.Nodes[n].Path)]++
			of := &other
			if g.Nodes[n].Kind == KindFile {
				of = &file
			}
			if *of < 0 || best(n, *of) < 0 {
				*of = n
			}
		}
		namesake := other
		if other < 0 || file >= 0 && inside[file] >= fileNameLead*inside[other] {
			namesake = file
		}
		groups = append(groups, group{nodes: nodes, namesake: namesake, place: mostCommon(folders)})
	}
	slices.SortFunc(groups, func(a, b group) int {
		return cmp.Or(cmp.Compare(len(b.nodes), len(a.nodes)), cmp.Compare(a.namesake, b.namesake))
	})

	type label struct{ name, place string }
	labelOf := func(gr group) label { return label{g.Nodes[gr.namesake].Name, gr.place} }
	uses := make(map[label]int)
	for _, gr := range groups {
		uses[labelOf(gr)]++
	}
	for i, gr := range groups {
		namesake := g.Nodes[gr.namesake]
		place := gr.place
		if uses[labelOf(gr)] > 1 {
			place = namesake.Path // the folder does not tell them apart
		}
		g.Groups = append(g.Groups, Group{ID: namesake.ID, Name: namesake.Name, Place: place})
		for _, n := range gr.nodes {
			g.Nodes[n].Group = i
		}
	}
}

// folderOf is a path's folder, "" for the repository's root.
func folderOf(path string) string {
	return path[:max(strings.LastIndexByte(path, '/'), 0)]
}

// mostCommon is the folder with the highest count, the first by name on a tie.
func mostCommon(folders map[string]int) string {
	found, most := "", 0
	for folder, n := range folders {
		if n > most || n == most && folder < found {
			found, most = folder, n
		}
	}
	return found
}
