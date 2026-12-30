package codegraph

import (
	"cmp"
	"container/heap"
	"math"
	"path"
	"slices"
	"strings"
)

// The parts of a node's score.
const (
	// A name the question covers none of costs this much, and the covered share gives it back.
	nameFloor = 0.7
	linkBonus = 0.06 // for each doubling of 1 + the node's links
	sqlFactor = 0.6  // migrations repeat every table's name
)

const relImports = "imports"

// An answer starts with names typed exactly and the best nodes, then grows along links.
const (
	maxStarts        = 6
	maxStartsPerFile = 2
)

// A node's priority when the answer grows: ownPull times its own score, and reachPull times the
// score of the node it is reached from, weakened by the kind of link and by its own links.
const (
	ownPull     = 1.5
	reachPull   = 0.5
	passedOn    = 0.6 // of a reached node's priority, which stands for its score
	guessPull   = 0.7
	linkDamping = 4 // the bigger, the less a heavily linked node is held back
)

// pullOf is how strongly a relation draws a node into an answer: containment, an import of a
// file and an import of a name less than the rest, which draw 1.
var pullOf = map[string]float64{relContains: 0.35, relImportsFrom: 0.4, relImports: 0.3}

// Answer is what a question found.
type Answer struct {
	Nodes   []int    // best first
	Links   []int    // among Nodes
	Matched int      // nodes with at least one of the question's words
	Unknown []string // the question's words the graph does not have, as typed
}

// Search answers a question with at most limit nodes. With expand, the best nodes start the
// answer and it grows along links; without, the answer is the nodes whose names or paths match
// the question, and then those its words match.
func (x *Index) Search(question string, limit int, expand bool) Answer {
	question = strings.TrimSpace(question)
	if question == "" {
		return Answer{}
	}
	found, unknown := x.scores(question)
	answer := Answer{Matched: len(found), Unknown: unknown}
	if limit < 1 {
		return answer
	}
	slices.SortFunc(found, func(a, b hit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.node, b.node))
	})
	if expand {
		answer.Nodes = x.grow(question, found, limit)
	} else {
		answer.Nodes = x.matches(question, found, limit)
	}
	answer.Links = x.LinksAmong(answer.Nodes)
	return answer
}

// terms gives the words of a question to look for, as word IDs in the question's order, each
// once, and the words the graph does not have, as typed. Common words and the repository's own
// name are left out.
func (x *Index) terms(question string) (ids []int, unknown []string) {
	var typed, forms []string
	eachWord(question, func(word string) {
		if form := wordForm(word); form != "" {
			typed, forms = append(typed, word), append(forms, form)
		}
	})
	seen := make(map[string]bool)
	for i := 0; i < len(forms); {
		if n := len(x.ownName); n > 0 && i+n <= len(forms) && slices.Equal(forms[i:i+n], x.ownName) {
			i += n
			continue
		}
		word, form := typed[i], forms[i]
		i++
		if seen[form] || commonWords[strings.ToLower(word)] {
			continue
		}
		seen[form] = true
		if id, ok := x.wordIDs[form]; ok {
			ids = append(ids, id)
		} else {
			unknown = append(unknown, word)
		}
	}
	return ids, unknown
}

type hit struct {
	node  int
	score float64
}

// scores scores every node that has a word of the question, in no order that matters.
func (x *Index) scores(question string) (found []hit, unknown []string) {
	ids, unknown := x.terms(question)

	// Sums of weights: by place, of the words a node has, and of those in its name.
	type sums struct{ placed, had, named float64 }
	var all []sums
	at := make(map[int]int) // node -> its place in found and all
	total := 0.0            // the weight of the question's words
	for _, id := range ids {
		w := x.weight[id]
		total += w
		for _, p := range x.postings[x.postFrom[id]:x.postFrom[id+1]] {
			i, ok := at[p.node()]
			if !ok {
				i = len(found)
				at[p.node()] = i
				found = append(found, hit{node: p.node()})
				all = append(all, sums{})
			}
			all[i].placed += w * placeWeight[p.place()]
			all[i].had += w
			if p.place() == inName {
				all[i].named += w
			}
		}
	}

	for i := range found {
		n, s := found[i].node, all[i]
		covered := 0.0
		if x.nameWeight[n] > 0 { // a name such as "_" has no words
			covered = s.named / x.nameWeight[n]
		}
		score := s.placed / total * (s.had / total) *
			(nameFloor + (1-nameFloor)*covered) *
			(1 + linkBonus*math.Log2(float64(1+x.Degree(n))))
		if strings.EqualFold(path.Ext(x.g.Nodes[n].Path), ".sql") {
			score *= sqlFactor
		}
		found[i].score = score
	}
	return found, unknown
}

// grow starts an answer and follows links from it, the best node first. found is sorted, best
// first.
func (x *Index) grow(question string, found []hit, limit int) []int {
	score := make(map[int]float64, len(found))
	for _, h := range found {
		score[h.node] = h.score
	}
	taken := make(map[int]bool)
	answer := x.starts(question, found, min(maxStarts, limit))
	for _, n := range answer {
		taken[n] = true
	}

	var next frontier
	best := make(map[int]float64) // the highest priority a node is in the frontier with
	reach := func(from int, passes float64) {
		for _, nb := range x.neighboursOf(from) {
			if taken[nb.Node] {
				continue
			}
			link := x.g.Links[nb.Link]
			pull, ok := pullOf[link.Relation]
			if !ok {
				pull = 1
			}
			if link.Guess {
				pull *= guessPull
			}
			priority := ownPull*score[nb.Node] +
				reachPull*passes*pull/(1+math.Log2(float64(1+x.Degree(nb.Node)))/linkDamping)
			// A node comes out by its best priority, so no other is worth keeping.
			if had, in := best[nb.Node]; !in || priority > had {
				best[nb.Node] = priority
				heap.Push(&next, hit{nb.Node, priority})
			}
		}
	}
	for _, n := range answer {
		reach(n, score[n])
	}
	for next.Len() > 0 && len(answer) < limit {
		// A node is in the frontier once for each rise of its priority, and comes out by the best.
		h := heap.Pop(&next).(hit)
		if taken[h.node] {
			continue
		}
		taken[h.node] = true
		answer = append(answer, h.node)
		if len(answer) < limit { // the last node's links lead nowhere
			reach(h.node, passedOn*h.score)
		}
	}
	return answer
}

// frontier is a max-heap of the nodes an answer can grow to; ties go to the lower ID.
type frontier []hit

func (f frontier) Len() int { return len(f) }

func (f frontier) Less(i, j int) bool {
	return f[i].score > f[j].score || f[i].score == f[j].score && f[i].node < f[j].node
}

func (f frontier) Swap(i, j int) { f[i], f[j] = f[j], f[i] }

func (f *frontier) Push(h any) { *f = append(*f, h.(hit)) }

func (f *frontier) Pop() any {
	last := (*f)[len(*f)-1]
	*f = (*f)[:len(*f)-1]
	return last
}

// starts is the first nodes of an answer, at most most of them: the names typed exactly, then the
// best nodes, at most two from one file and one of each name. found is sorted, best first.
func (x *Index) starts(question string, found []hit, most int) []int {
	var starts []int
	taken := make(map[int]bool)
	files, names := make(map[string]int), make(map[string]bool)
	add := func(n int) {
		starts = append(starts, n)
		taken[n] = true
		files[x.g.Nodes[n].Path]++
		names[x.g.Nodes[n].Name] = true
	}
	for _, n := range x.namedIn(question, most) {
		add(n)
	}
	for _, h := range found {
		if len(starts) >= most {
			break
		}
		node := x.g.Nodes[h.node]
		if !taken[h.node] && files[node.Path] < maxStartsPerFile && !names[node.Name] {
			add(h.node)
		}
	}
	return starts
}

// matches is the nodes whose names or paths match the question, in any case, and then the nodes
// of found, which is sorted, best first.
func (x *Index) matches(question string, found []hit, limit int) []int {
	const (
		equal = iota
		starting
		containing
		none
	)
	var classes [none][]int
	// A question of nothing but "()" matches no name: every string contains what is left of it.
	if q := bare(strings.ToLower(question)); q != "" {
		paths := make(map[string]int) // lower-case path -> its class
		for _, n := range x.ranked {
			name, method, file := x.names.folded.of(n)
			inPath, ok := paths[file]
			if !ok {
				switch {
				case file == q:
					inPath = equal
				case strings.HasPrefix(file, q):
					inPath = starting
				case strings.Contains(file, q):
					inPath = containing
				default:
					inPath = none
				}
				paths[file] = inPath
			}
			class := none
			switch name, method = bare(name), bare(method); {
			case name == q || method == q:
				class = equal
			case strings.HasPrefix(name, q) || strings.HasPrefix(method, q):
				class = starting
			case strings.Contains(name, q):
				class = containing
			}
			if class = min(class, inPath); class < none && len(classes[class]) < limit {
				classes[class] = append(classes[class], n)
			}
		}
	}

	answer := slices.Concat(classes[equal], classes[starting], classes[containing])
	answer = answer[:min(limit, len(answer))]
	taken := make(map[int]bool, len(answer))
	for _, n := range answer {
		taken[n] = true
	}
	for _, h := range found {
		if len(answer) >= limit {
			break
		}
		if !taken[h.node] {
			answer = append(answer, h.node)
		}
	}
	return answer
}
