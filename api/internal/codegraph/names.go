package codegraph

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// MaxFits is how many nodes a name may stand for. All are tried.
const MaxFits = 10

// NotFoundError says that nothing has the name.
type NotFoundError struct{ Name string }

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("nothing in the code graph is named %q", e.Name)
}

// AmbiguousError says that a name fits too many to try them all.
type AmbiguousError struct {
	Name       string
	Fits       int
	Candidates []string // the most linked: a node's "name path:line", a group's "name · place"
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("%q fits %d in the code graph, among them %s", e.Name, e.Fits, strings.Join(e.Candidates, "; "))
}

// bare is a name without the brackets of a function.
func bare(name string) string { return strings.TrimSuffix(name, "()") }

// A ref is a node under one of its two names: as printed, or a method's without its type.
type ref int

func refTo(node int) ref       { return ref(node << 1) }
func methodRefTo(node int) ref { return ref(node<<1 | 1) }

func (r ref) node() int      { return int(r >> 1) }
func (r ref) isMethod() bool { return r&1 == 1 }

// sorted finds the refs of a key without going through the rest: its refs are sorted by their keys,
// and those of one key by their node's links.
type sorted[K any] struct {
	refs    []ref
	key     func(ref) K
	compare func(a, b K) int
}

func newSorted[K any](x *Index, refs []ref, key func(ref) K, compare func(a, b K) int) sorted[K] {
	slices.SortFunc(refs, func(a, b ref) int {
		return cmp.Or(compare(key(a), key(b)), x.byLinks(a.node(), b.node()))
	})
	return sorted[K]{refs, key, compare}
}

// find gives the refs of a key, the most linked first.
func (t sorted[K]) find(key K) []ref {
	from, _ := slices.BinarySearchFunc(t.refs, key, func(r ref, key K) int { return t.compare(t.key(r), key) })
	to, _ := slices.BinarySearchFunc(t.refs[from:], key, func(r ref, key K) int {
		if t.compare(t.key(r), key) > 0 {
			return 1
		}
		return -1
	})
	return t.refs[from : from+to]
}

type pathLine struct {
	path string
	line int
}

type pathName struct{ path, name string }

// forms is the lookups of names and paths in one form of case.
type forms struct {
	// of gives a node's name, its method's name without the type ("" for no method) and its
	// path.
	of         func(node int) (name, method, path string)
	byPath     sorted[string] // one node of each path
	byName     sorted[string] // by name as printed, without "()"
	byMethod   sorted[string] // by a method's name without its type and "()"
	byPathLine sorted[pathLine]
	byPathName sorted[pathName] // by either name
}

// lookup gives the nodes that a name fits, the first way of reading it that fits any.
func (f *forms) lookup(name string, longestPath int) []ref {
	// A colon can be part of a path or of a name: it splits the two where the left is a path.
	for at := 0; at <= longestPath && at < len(name); at++ {
		if name[at] != ':' || len(f.byPath.find(name[:at])) == 0 {
			continue
		}
		file, rest := name[:at], name[at+1:]
		if line, err := strconv.Atoi(rest); err == nil && line > 0 {
			if found := f.byPathLine.find(pathLine{file, line}); len(found) > 0 {
				return found
			}
		}
		if found := f.byPathName.find(pathName{file, bare(rest)}); len(found) > 0 {
			return found
		}
	}
	if found := f.byPath.find(name); len(found) > 0 {
		return found
	}
	if found := f.byName.find(bare(name)); len(found) > 0 {
		return found
	}
	return f.byMethod.find(bare(name))
}

// nameTables is what names of nodes and groups are looked up in.
type nameTables struct {
	exact, folded forms // as written, and in lower case
	longestPath   int   // bytes

	groupIDs map[string]int
	// Groups by "name · place" and by name, as written and in lower case. Those of one key are in
	// the order of their namesakes' links.
	labels, labelsFolded, groupNames, groupNamesFolded map[string][]int
}

func (x *Index) indexNames() {
	g := x.g
	methods := make([]string, len(g.Nodes)) // a method's name without its type
	for n, node := range g.Nodes {
		if node.Kind == KindFunction {
			if dot := strings.LastIndexByte(node.Name, '.'); dot >= 0 {
				methods[n] = node.Name[dot+1:]
			}
		}
	}

	// A path stands for its file, or for the most linked node in it.
	stands := make(map[string]int)
	for _, n := range x.ranked {
		node := g.Nodes[n]
		if other, ok := stands[node.Path]; !ok || node.Kind == KindFile && g.Nodes[other].Kind != KindFile {
			stands[node.Path] = n
		}
		x.names.longestPath = max(x.names.longestPath, len(node.Path))
	}

	x.names.exact = x.formsOf(stands, func(n int) (string, string, string) {
		return g.Nodes[n].Name, methods[n], g.Nodes[n].Path
	})

	names, lowMethods, paths := make([]string, len(g.Nodes)), make([]string, len(g.Nodes)), make([]string, len(g.Nodes))
	lowered := make(map[string]string, len(stands)) // a path is shared by all of its file
	for n, node := range g.Nodes {
		names[n], lowMethods[n] = strings.ToLower(node.Name), strings.ToLower(methods[n])
		low, ok := lowered[node.Path]
		if !ok {
			low = strings.ToLower(node.Path)
			lowered[node.Path] = low
		}
		paths[n] = low
		x.names.longestPath = max(x.names.longestPath, len(low))
	}
	x.names.folded = x.formsOf(stands, func(n int) (string, string, string) {
		return names[n], lowMethods[n], paths[n]
	})

	x.indexGroupNames()
}

func (x *Index) formsOf(stands map[string]int, of func(int) (string, string, string)) forms {
	name := func(r ref) string {
		full, method, _ := of(r.node())
		if r.isMethod() {
			return bare(method)
		}
		return bare(full)
	}
	file := func(r ref) string {
		_, _, path := of(r.node())
		return path
	}

	var files, full, method, lines, both []ref
	for _, n := range stands {
		files = append(files, refTo(n))
	}
	for n, node := range x.g.Nodes {
		if name(refTo(n)) != "" {
			full = append(full, refTo(n))
		}
		if name(methodRefTo(n)) != "" {
			method = append(method, methodRefTo(n))
		}
		if node.Line > 0 {
			lines = append(lines, refTo(n))
		}
	}
	both = slices.Concat(full, method)

	return forms{
		of:       of,
		byPath:   newSorted(x, files, file, strings.Compare),
		byName:   newSorted(x, full, name, strings.Compare),
		byMethod: newSorted(x, method, name, strings.Compare),
		byPathLine: newSorted(x, lines, func(r ref) pathLine { return pathLine{file(r), x.g.Nodes[r.node()].Line} },
			func(a, b pathLine) int {
				return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(a.line, b.line))
			}),
		byPathName: newSorted(x, both, func(r ref) pathName { return pathName{file(r), name(r)} },
			func(a, b pathName) int {
				return cmp.Or(strings.Compare(a.path, b.path), strings.Compare(a.name, b.name))
			}),
	}
}

// label is how a group is printed. The root folder's place is "".
func label(name, place string) string { return strings.TrimSpace(name + " · " + place) }

func (x *Index) indexGroupNames() {
	t := &x.names
	t.groupIDs = make(map[string]int, len(x.g.Groups))
	rank := make([]int, len(x.g.Nodes))
	for at, n := range x.ranked {
		rank[n] = at
	}
	namesake := make([]int, len(x.g.Groups)) // its place in x.ranked
	order := make([]int, len(x.g.Groups))
	for i, group := range x.g.Groups {
		order[i] = i
		t.groupIDs[group.ID] = i
		namesake[i] = len(x.g.Nodes)
		if n, ok := x.ByID(group.ID); ok {
			namesake[i] = rank[n]
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(namesake[a], namesake[b]) })

	t.labels, t.labelsFolded = make(map[string][]int), make(map[string][]int)
	t.groupNames, t.groupNamesFolded = make(map[string][]int), make(map[string][]int)
	add := func(to map[string][]int, key string, group int) {
		// A group can reach one key twice, and then does so in turn.
		if list := to[key]; key != "" && (len(list) == 0 || list[len(list)-1] != group) {
			to[key] = append(list, group)
		}
	}
	for _, i := range order {
		group := x.g.Groups[i]
		for _, key := range []string{label(group.Name, group.Place), label(bare(group.Name), group.Place)} {
			add(t.labels, key, i)
			add(t.labelsFolded, strings.ToLower(key), i)
		}
		add(t.groupNames, bare(group.Name), i)
		add(t.groupNamesFolded, strings.ToLower(bare(group.Name)), i)
	}
}

// ByID gives the node with exactly this ID.
func (x *Index) ByID(id string) (int, bool) {
	if id == "" {
		return 0, false
	}
	return slices.BinarySearchFunc(x.g.Nodes, id, func(n Node, id string) int { return strings.Compare(n.ID, id) })
}

// fits gives the nodes that a name fits, the most linked first: matches in the same case win,
// and an ID is tried last.
func (x *Index) fits(name string) []ref {
	if name == "" {
		return nil
	}
	if found := x.names.exact.lookup(name, x.names.longestPath); len(found) > 0 {
		return found
	}
	if found := x.names.folded.lookup(strings.ToLower(name), x.names.longestPath); len(found) > 0 {
		return found
	}
	return x.refsOfID(name)
}

// refsOfID is the ref of the node with exactly this ID, if there is one.
func (x *Index) refsOfID(id string) []ref {
	if n, ok := x.ByID(id); ok {
		return []ref{refTo(n)}
	}
	return nil
}

// nodesOf is the nodes of refs, in their order, which from a lookup is the most linked first.
func nodesOf(found []ref) []int {
	nodes := make([]int, len(found))
	for i, r := range found {
		nodes[i] = r.node()
	}
	return nodes
}

// Find gives the nodes that a name stands for, 1 to MaxFits of them, by ID. A name is a printed
// name with or without "()", a method's name without its type, a path, "path:line", "path:name"
// or an ID.
func (x *Index) Find(name string) ([]int, error) {
	name = strings.TrimSpace(name)
	found := x.fits(name)
	switch {
	case len(found) == 0:
		return nil, &NotFoundError{Name: name}
	case len(found) > MaxFits:
		candidates := make([]string, MaxFits)
		for i, r := range found[:MaxFits] {
			candidates[i] = x.g.Nodes[r.node()].Name + " " + x.g.Nodes[r.node()].Where()
		}
		return nil, &AmbiguousError{Name: name, Fits: len(found), Candidates: candidates}
	}
	nodes := nodesOf(found)
	slices.Sort(nodes) // by ID, as the graph's nodes are
	return nodes, nil
}

// FindGroup gives the group that an ID, "name · place" or a name stands for.
func (x *Index) FindGroup(name string) (int, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, &NotFoundError{}
	}
	t := &x.names
	if group, ok := t.groupIDs[name]; ok {
		return group, nil
	}
	low := strings.ToLower(name)
	for _, found := range [][]int{t.labels[name], t.groupNames[bare(name)], t.labelsFolded[low], t.groupNamesFolded[bare(low)]} {
		switch {
		case len(found) == 1:
			return found[0], nil
		case len(found) > 1:
			candidates := make([]string, min(MaxFits, len(found)))
			for i := range candidates {
				candidates[i] = label(x.g.Groups[found[i]].Name, x.g.Groups[found[i]].Place)
			}
			return 0, &AmbiguousError{Name: name, Fits: len(found), Candidates: candidates}
		}
	}
	return 0, &NotFoundError{Name: name}
}
