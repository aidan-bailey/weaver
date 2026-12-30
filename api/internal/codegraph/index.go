package codegraph

import (
	"cmp"
	"math"
	"slices"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Where a node has a word, from the place that counts most.
const (
	inName = iota
	inFirstSentence
	inComment // the rest of it
	inPath
)

// An index takes at most this many distinct words, the first that the nodes give. Each costs tens
// of bytes in an API that has 512 MB, and a graph made for it holds millions; a real repository
// has a few thousand. A question's word past the limit reads as unknown, and names are still found
// by name.
const maxIndexedWords = 250_000

// placeWeight is what a word counts in each of those places.
var placeWeight = [...]float64{inName: 1, inFirstSentence: 0.8, inComment: 0.4, inPath: 0.3}

// A posting is a node that has a word, and the best place it has it in.
type posting uint32

const placeBits = 2

func postingOf(node, place int) posting { return posting(node<<placeBits | place) }

func (p posting) node() int  { return int(p >> placeBits) }
func (p posting) place() int { return int(p & (1<<placeBits - 1)) }

// Neighbour is a node linked with another, either way, and the link's index into Graph.Links.
type Neighbour struct{ Node, Link int }

// Index answers questions about one graph, finds its nodes and groups by name, finds routes and
// outlines it. All but the outline, which is worked out at the first asking, is made with it and
// not changed, so it is safe for concurrent use.
type Index struct {
	g *Graph

	// Node n's neighbours are near[nearFrom[n]:nearFrom[n+1]], in Neighbours' order, and the
	// links that start at it are g.Links[outFrom[n]:outFrom[n+1]].
	near     []Neighbour
	nearFrom []int
	outFrom  []int
	members  [][]int // by group, in Members' order
	ranked   []int   // every node: the most linked first, then by ID

	ownName []string       // the words of the repository's name
	wordIDs map[string]int // by the form a word is matched in
	// Word w has weight[w] and the nodes of postings[postFrom[w]:postFrom[w+1]].
	weight     []float64
	postings   []posting
	postFrom   []int
	nameWeight []float64 // of all the indexed words of a node's name

	names nameTables

	outline func() Outline // worked out once
}

// NewIndex makes the index of a graph, which must not change afterwards. repository is the
// repository's short name, which questions leave out.
func NewIndex(g *Graph, repository string) *Index { return newIndex(g, repository, maxIndexedWords) }

// newIndex is NewIndex with the limit of distinct words.
func newIndex(g *Graph, repository string, maxWords int) *Index {
	x := &Index{g: g, ownName: wordsOf(repository)}
	x.indexLinks()
	x.indexGroups()
	x.indexWords(maxWords)
	x.indexNames()
	x.outline = sync.OnceValue(x.countOutline)
	return x
}

// Graph is the graph the index was made of. It is shared, not copied: callers only read it.
func (x *Index) Graph() *Graph { return x.g }

// Degree is how many links a node has, either way.
func (x *Index) Degree(node int) int { return x.nearFrom[node+1] - x.nearFrom[node] }

// Neighbours lists the nodes linked with a node: sure links before guesses, then the most linked,
// then by ID.
func (x *Index) Neighbours(node int) []Neighbour { return slices.Clone(x.neighboursOf(node)) }

// neighboursOf is Neighbours without the copy, for the package to read and not to change. It has
// no room to append into, which would write over the next node's.
func (x *Index) neighboursOf(node int) []Neighbour {
	from, to := x.nearFrom[node], x.nearFrom[node+1]
	return x.near[from:to:to]
}

// Members lists a group's nodes: the most links inside the group first, then the most in all,
// then by ID.
func (x *Index) Members(group int) []int { return slices.Clone(x.membersOf(group)) }

// membersOf is Members without the copy, for the package to read and not to change. An append to
// it copies.
func (x *Index) membersOf(group int) []int { return slices.Clip(x.members[group]) }

// LinksAmong gives the links between the nodes, as indexes into Graph.Links, in its order.
func (x *Index) LinksAmong(nodes []int) []int {
	among := make(map[int]bool, len(nodes))
	for _, n := range nodes {
		among[n] = true
	}
	var links []int
	for n := range among {
		for i := x.outFrom[n]; i < x.outFrom[n+1]; i++ {
			if among[x.g.Links[i].To] {
				links = append(links, i)
			}
		}
	}
	slices.Sort(links)
	return links
}

// byLinks orders nodes: the most linked first, then by ID.
func (x *Index) byLinks(a, b int) int {
	return cmp.Or(cmp.Compare(x.Degree(b), x.Degree(a)), cmp.Compare(a, b))
}

func (x *Index) indexLinks() {
	nodes, links := len(x.g.Nodes), x.g.Links
	x.nearFrom, x.outFrom = make([]int, nodes+1), make([]int, nodes+1)
	for _, l := range links {
		x.nearFrom[l.From+1]++
		x.nearFrom[l.To+1]++
		x.outFrom[l.From+1]++
	}
	for n := range nodes {
		x.nearFrom[n+1] += x.nearFrom[n]
		x.outFrom[n+1] += x.outFrom[n]
	}

	x.near = make([]Neighbour, 2*len(links))
	next := slices.Clone(x.nearFrom)
	add := func(at int, nb Neighbour) {
		x.near[next[at]] = nb
		next[at]++
	}
	for i, l := range links {
		add(l.From, Neighbour{Node: l.To, Link: i})
		add(l.To, Neighbour{Node: l.From, Link: i})
	}
	guess := func(nb Neighbour) int {
		if links[nb.Link].Guess {
			return 1
		}
		return 0
	}
	x.ranked = make([]int, nodes)
	for n := range nodes {
		x.ranked[n] = n
	}
	slices.SortFunc(x.ranked, x.byLinks)
	for n := range nodes {
		slices.SortFunc(x.near[x.nearFrom[n]:x.nearFrom[n+1]], func(a, b Neighbour) int {
			return cmp.Or(cmp.Compare(guess(a), guess(b)), x.byLinks(a.Node, b.Node))
		})
	}
}

func (x *Index) indexGroups() {
	inside := make([]int, len(x.g.Nodes)) // a node's links to its own group
	for _, l := range x.g.Links {
		if x.g.Nodes[l.From].Group == x.g.Nodes[l.To].Group {
			inside[l.From]++
			inside[l.To]++
		}
	}
	x.members = make([][]int, len(x.g.Groups))
	for n, node := range x.g.Nodes {
		x.members[node.Group] = append(x.members[node.Group], n)
	}
	for _, members := range x.members {
		slices.SortFunc(members, func(a, b int) int {
			return cmp.Or(cmp.Compare(inside[b], inside[a]), x.byLinks(a, b))
		})
	}
}

// indexWords makes a posting list of each word of the names, comments and paths, up to maxWords
// words, and weighs the words.
func (x *Index) indexWords(maxWords int) {
	x.wordIDs = make(map[string]int)
	typed := make(map[string]int) // a word as typed -> its ID, -1 for none: most come back often
	var lists [][]posting
	node, place := 0, 0
	add := func(word string) {
		id, known := typed[word]
		if !known {
			id = -1
			if form := wordForm(word); form != "" {
				if at, ok := x.wordIDs[form]; ok {
					id = at
				} else if len(lists) < maxWords {
					id = len(lists)
					x.wordIDs[form] = id
					lists = append(lists, nil)
				}
			}
			// No more are remembered than words are taken: the map is full by the time a word is
			// past the limit, and so does not grow with the words of a graph made to have many.
			if len(typed) < maxWords {
				typed[word] = id
			}
		}
		// A node's places are read best first, so its first posting of a word is the one to keep.
		if id >= 0 && (len(lists[id]) == 0 || lists[id][len(lists[id])-1].node() != node) {
			lists[id] = append(lists[id], postingOf(node, place))
		}
	}
	for n, nd := range x.g.Nodes {
		node = n
		first, rest := firstSentence(nd.Comment)
		for at, text := range [...]string{inName: nd.Name, inFirstSentence: first, inComment: rest, inPath: nd.Path} {
			place = at
			eachWord(text, add)
		}
	}

	total := 0
	for _, list := range lists {
		total += len(list)
	}
	x.weight = make([]float64, len(lists))
	x.postings = make([]posting, 0, total)
	x.postFrom = make([]int, 1, len(lists)+1)
	x.nameWeight = make([]float64, len(x.g.Nodes))
	// Word by word, so that names of the same words add up to the same sum to the last bit.
	for id, list := range lists {
		x.weight[id] = math.Log(1 + float64(len(x.g.Nodes))/float64(len(list)))
		for _, p := range list {
			if p.place() == inName {
				x.nameWeight[p.node()] += x.weight[id]
			}
		}
		x.postings = append(x.postings, list...)
		x.postFrom = append(x.postFrom, len(x.postings))
	}
}

// firstSentence cuts a comment after its first sentence: at the first full stop that follows a
// small letter, a digit, ")" or a backtick and has a space after it.
func firstSentence(comment string) (first, rest string) {
	for i := 1; i+1 < len(comment); i++ {
		if comment[i] != '.' || comment[i+1] != ' ' {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(comment[:i])
		if isSmall(before) || unicode.IsDigit(before) || before == ')' || before == '`' {
			return comment[:i+1], comment[i+1:]
		}
	}
	return comment, ""
}
