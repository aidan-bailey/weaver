package codegraph

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// ErrExtractorVersion says that graph.json is not from the pinned graphify.
var ErrExtractorVersion = errors.New("graphify is not the pinned version")

const maxNameLen = 200 // characters

// noCommunity is the community of every node that graphify gave no usable one.
const noCommunity = -1

// The relations that the corrections depend on.
const (
	relContains      = "contains"
	relMethod        = "method"
	relRationaleFor  = "rationale_for"
	relImportsFrom   = "imports_from"
	relDispatchesTo  = "dispatches_to"
	relImplementedBy = "implemented_by"
)

// An interface of one method that more than this many types fit says nothing about who is called.
const maxOneMethodTypes = 3

// FromGraphify reads graph.json. code is the exported directory, files the code files in it.
//
// Whatever wrote graph.json has parsed code that nobody reviewed, so only the paths in files are
// opened. Keeping code from leading outside the export is the caller's part, as os.Root.FS does.
func FromGraphify(r io.Reader, code fs.FS, files []string) (*Graph, error) {
	g, community, err := read(r, code, files)
	if err != nil {
		return nil, err
	}
	addGroups(g, community)
	return g, nil
}

// read is FromGraphify without the groups, and with graphify's community of each node, by the
// node's index.
func read(r io.Reader, code fs.FS, files []string) (*Graph, []int, error) {
	raw, err := decodeExtraction(r, files)
	if err != nil {
		return nil, nil, fmt.Errorf("reading graph.json: %w", err)
	}

	slices.SortFunc(raw.nodes, func(a, b rawNode) int { return strings.Compare(a.id, b.id) })
	g := &Graph{Nodes: make([]Node, len(raw.nodes))}
	community := make([]int, len(raw.nodes))
	index := make(map[string]int, len(raw.nodes))
	for i, n := range raw.nodes {
		index[n.id] = i
		community[i] = n.community
		g.Nodes[i] = Node{ID: n.id, Path: n.path, Line: n.line, Kind: kindOf(n.label, n.path)}
		if g.Nodes[i].Kind == KindFile {
			g.Nodes[i].Line = 0
		}
	}

	owner := addLinks(g, raw, index)
	for i, n := range raw.nodes {
		name := n.label
		if t, ok := owner[i]; ok && strings.HasPrefix(name, ".") {
			// Cut first, or a long type name is copied whole for each of its methods.
			name = cut(raw.nodes[t].label, maxNameLen) + name
		}
		g.Nodes[i].Name = cut(name, maxNameLen)
	}

	addComments(g, code)
	return g, community, nil
}

func kindOf(label, file string) Kind {
	switch {
	case path.Base(label) == path.Base(file):
		return KindFile
	case strings.HasSuffix(label, "()"):
		return KindFunction
	default:
		return KindDefinition
	}
}

// addLinks fills g.Links, and the comments that graphify found itself. It returns the type of
// each method, by index.
func addLinks(g *Graph, raw *extraction, index map[string]int) map[int]int {
	// kept gives a link's ends when both are nodes of the graph.
	kept := func(l rawLink) (from, to int, ok bool) {
		from, fromOK := index[l.source]
		to, toOK := index[l.target]
		return from, to, fromOK && toOK
	}

	owner := make(map[int]int)    // method -> its type
	methods := make(map[int]int)  // type -> its method links
	dispatch := make(map[int]int) // interface method -> its dispatches_to links
	for _, l := range raw.links {
		if l.relation == relRationaleFor {
			// Its source is a rationale, which is not a node of the graph.
			if to, ok := index[l.target]; ok && g.Nodes[to].Comment == "" {
				g.Nodes[to].Comment = raw.rationales[l.source]
			}
			continue
		}
		from, to, ok := kept(l)
		if !ok {
			continue
		}
		switch l.relation {
		case relMethod:
			methods[from]++
			if _, known := owner[to]; !known {
				owner[to] = from
			}
		case relDispatchesTo:
			dispatch[from]++
		}
	}

	type pair struct{ low, high int }
	at := make(map[pair]int) // the pair's place in g.Links
	pairOf := func(l Link) pair { return pair{min(l.From, l.To), max(l.From, l.To)} }
	add := func(l Link) {
		if i, linked := at[pairOf(l)]; !linked {
			at[pairOf(l)] = len(g.Links)
			g.Links = append(g.Links, l)
		} else if g.Links[i].Relation == relContains {
			g.Links[i] = l
		}
	}

	var implemented []Link
	for _, l := range raw.links {
		from, to, ok := kept(l)
		if !ok || from == to || l.relation == relRationaleFor {
			continue
		}
		// A Go file is linked to every file of each package it imports.
		if l.relation == relImportsFrom && strings.EqualFold(path.Ext(g.Nodes[from].Path), ".go") {
			continue
		}
		if l.relation == relDispatchesTo {
			iface, hasIface := owner[from]
			if hasIface && methods[iface] == 1 && dispatch[from] > maxOneMethodTypes {
				continue
			}
			if impl, hasImpl := owner[to]; hasIface && hasImpl && iface != impl {
				implemented = append(implemented, Link{From: iface, To: impl, Relation: relImplementedBy, Guess: true})
			}
		}
		add(Link{From: from, To: to, Relation: l.relation, Guess: l.guess})
	}
	// Last, and only for a pair that nothing else links.
	for _, l := range implemented {
		if _, linked := at[pairOf(l)]; !linked {
			add(l)
		}
	}

	slices.SortFunc(g.Links, func(a, b Link) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	return owner
}

// extraction is what is kept of graph.json while it is read.
type extraction struct {
	nodes      []rawNode         // those in a code file, rationales aside
	rationales map[string]string // a docstring by its node's ID
	links      []rawLink
}

type rawNode struct {
	id, label, path string
	line, community int
}

type rawLink struct {
	source, target, relation string
	guess                    bool
}

// decodeExtraction reads graph.json one node and one link at a time.
func decodeExtraction(r io.Reader, files []string) (*extraction, error) {
	dec := json.NewDecoder(r)
	out := &extraction{rationales: make(map[string]string)}
	isFile := make(map[string]bool, len(files))
	for _, f := range files {
		isFile[f] = true
	}
	seen := make(map[string]bool) // node IDs: the first node of an ID counts
	words := make(map[string]string)
	intern := func(s string) string { // a link's strings repeat many times over
		if w, ok := words[s]; ok {
			return w
		}
		words[s] = s
		return s
	}

	node := func() error {
		var n struct {
			ID        string          `json:"id"`
			Label     string          `json:"label"`
			Path      string          `json:"source_file"`
			Location  json.RawMessage `json:"source_location"`
			Community json.RawMessage `json:"community"`
			FileType  string          `json:"file_type"`
		}
		if err := dec.Decode(&n); err != nil {
			return err
		}
		if seen[n.ID] {
			return nil
		}
		id := intern(n.ID)
		seen[id] = true
		switch {
		case n.FileType == "rationale":
			out.rationales[id] = cut(strings.Join(strings.Fields(n.Label), " "), maxCommentLen)
		case isFile[n.Path]:
			out.nodes = append(out.nodes, rawNode{
				id: id, label: n.Label, path: intern(n.Path),
				line: lineOf(n.Location), community: communityOf(n.Community),
			})
		}
		return nil
	}

	link := func() error {
		var l struct {
			Source     string `json:"source"`
			Target     string `json:"target"`
			Relation   string `json:"relation"`
			Confidence string `json:"confidence"`
		}
		if err := dec.Decode(&l); err != nil {
			return err
		}
		out.links = append(out.links, rawLink{
			source: intern(l.Source), target: intern(l.Target), relation: intern(l.Relation),
			guess: l.Confidence == "INFERRED",
		})
		return nil
	}

	version := ""
	checkVersion := func() error {
		if version != ExtractorVersion {
			return fmt.Errorf("%w: it is from %q, want %s", ErrExtractorVersion, cut(version, 40), ExtractorVersion)
		}
		return nil
	}

	err := members(dec, '{', func() error {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		switch key {
		case "graph":
			var graph struct {
				Version string `json:"graphify_version"`
			}
			if err := dec.Decode(&graph); err != nil {
				return err
			}
			version = graph.Version
			return checkVersion() // at once: another version may shape the rest differently
		case "nodes":
			return members(dec, '[', node)
		case "links":
			return members(dec, '[', link)
		default:
			return skipValue(dec)
		}
	})
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF // the file is cut
	}
	if err != nil {
		return nil, err
	}
	return out, checkVersion()
}

// members reads an object or an array, as open says, calling one for each member.
func members(dec *json.Decoder, open json.Delim, one func() error) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if t != open {
		return fmt.Errorf("expected %q at byte %d", rune(open), dec.InputOffset())
	}
	for dec.More() {
		if err := one(); err != nil {
			return err
		}
	}
	_, err = dec.Token() // the closing bracket, which must be there
	return err
}

// skipValue reads past one value without holding it.
func skipValue(dec *json.Decoder) error {
	depth := 0
	for {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('['), json.Delim('{'):
			depth++
		case json.Delim(']'), json.Delim('}'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}

// lineOf reads "L166". Anything else is line 0.
func lineOf(location json.RawMessage) int {
	var s string
	if json.Unmarshal(location, &s) != nil {
		return 0
	}
	digits, ok := strings.CutPrefix(s, "L")
	line, err := strconv.Atoi(digits)
	if !ok || err != nil || line < 0 {
		return 0
	}
	return line
}

// communityOf reads graphify's group of a node, a whole number from 0.
func communityOf(value json.RawMessage) int {
	community, err := strconv.Atoi(string(value))
	if err != nil || community < 0 {
		return noCommunity
	}
	return community
}
