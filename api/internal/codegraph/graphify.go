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
	g, community, err := read(r, code, files, graphifyLimits)
	if err != nil {
		return nil, err
	}
	addGroups(g, community)
	return g, nil
}

// read is FromGraphify without the groups, and with graphify's community of each node, by the
// node's index.
func read(r io.Reader, code fs.FS, files []string, limits extractionLimits) (*Graph, []int, error) {
	raw, err := decodeExtraction(r, files, limits)
	if err != nil {
		return nil, nil, fmt.Errorf("reading graph.json: %w", err)
	}

	slices.SortFunc(raw.nodes, func(a, b rawNode) int { return strings.Compare(raw.words[a.id], raw.words[b.id]) })
	g := &Graph{Nodes: make([]Node, len(raw.nodes))}
	community := make([]int, len(raw.nodes))
	index := make([]int, len(raw.words)) // word -> the node it is the ID of, or -1
	for i := range index {
		index[i] = -1
	}
	for i, n := range raw.nodes {
		index[n.id] = i
		community[i] = n.community
		g.Nodes[i] = Node{ID: raw.words[n.id], Path: raw.words[n.path], Line: n.line, Kind: kindOf(n.label, raw.words[n.path])}
		if g.Nodes[i].Kind == KindFile {
			g.Nodes[i].Line = 0
		}
	}

	owner, err := addLinks(g, raw, index)
	if err != nil {
		return nil, nil, fmt.Errorf("reading graph.json: %w", err)
	}
	for i, n := range raw.nodes {
		name := n.label
		if t, ok := owner[i]; ok && strings.HasPrefix(name, ".") {
			// Cut first, or a long type name is copied whole for each of its methods.
			name = cut(raw.nodes[t].label, maxNameLen) + name
			if err := raw.hold(len(name)); err != nil {
				return nil, nil, fmt.Errorf("reading graph.json: %w", err)
			}
		}
		g.Nodes[i].Name = cut(name, maxNameLen)
	}

	if err := addComments(g, code, limits.stored); err != nil {
		return nil, nil, err
	}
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
func addLinks(g *Graph, raw *extraction, index []int) (map[int]int, error) {
	// kept gives a link's ends when both are nodes of the graph.
	kept := func(l rawLink) (from, to int, ok bool) {
		from, to = index[l.source], index[l.target]
		return from, to, from >= 0 && to >= 0
	}

	owner := make(map[int]int)    // method -> its type
	methods := make(map[int]int)  // type -> its method links
	dispatch := make(map[int]int) // interface method -> its dispatches_to links
	most := 0                     // links the graph can have
	for _, l := range raw.links {
		if raw.words[l.relation] == relRationaleFor {
			// Its source is a rationale, which is not a node of the graph.
			if to := index[l.target]; to >= 0 && g.Nodes[to].Comment == "" {
				g.Nodes[to].Comment = raw.rationales[l.source]
			}
			continue
		}
		from, to, ok := kept(l)
		if !ok {
			continue
		}
		most++
		switch raw.words[l.relation] {
		case relMethod:
			methods[from]++
			if _, known := owner[to]; !known {
				owner[to] = from
			}
		case relDispatchesTo:
			dispatch[from]++
		}
	}

	// tooWide says that a dispatch leads from the only method of an interface that too many types fit.
	tooWide := func(from int) bool {
		iface, ok := owner[from]
		return ok && methods[iface] == 1 && dispatch[from] > maxOneMethodTypes
	}
	// implemented gives the interface and the type that a dispatch between their methods links.
	implemented := func(l rawLink) (iface, impl int, ok bool) {
		from, to, ok := kept(l)
		if !ok || from == to || raw.words[l.relation] != relDispatchesTo || tooWide(from) {
			return 0, 0, false
		}
		iface, hasIface := owner[from]
		impl, hasImpl := owner[to]
		return iface, impl, hasIface && hasImpl && iface != impl
	}
	for _, l := range raw.links {
		if _, _, ok := implemented(l); ok {
			most++
			if err := raw.countLink(); err != nil {
				return nil, err
			}
		}
	}

	// As narrow as can be, and the links with room from the start: a graph may have millions.
	type pair struct{ low, high int32 }
	at := make(map[pair]int32) // the pair's place in g.Links
	pairOf := func(l Link) pair { return pair{int32(min(l.From, l.To)), int32(max(l.From, l.To))} }
	if most > 0 {
		g.Links = make([]Link, 0, most)
	}
	add := func(l Link) {
		if i, linked := at[pairOf(l)]; !linked {
			at[pairOf(l)] = int32(len(g.Links))
			g.Links = append(g.Links, l)
		} else if g.Links[i].Relation == relContains {
			g.Links[i] = l
		}
	}

	for _, l := range raw.links {
		from, to, ok := kept(l)
		relation := raw.words[l.relation]
		if !ok || from == to || relation == relRationaleFor {
			continue
		}
		// A Go file is linked to every file of each package it imports.
		if relation == relImportsFrom && strings.EqualFold(path.Ext(g.Nodes[from].Path), ".go") {
			continue
		}
		if relation == relDispatchesTo && tooWide(from) {
			continue
		}
		add(Link{From: from, To: to, Relation: relation, Guess: l.guess})
	}
	// Last, and only for a pair that nothing else links.
	for _, l := range raw.links {
		if iface, impl, ok := implemented(l); ok {
			link := Link{From: iface, To: impl, Relation: relImplementedBy, Guess: true}
			if _, linked := at[pairOf(link)]; !linked {
				add(link)
			}
		}
	}

	slices.SortFunc(g.Links, func(a, b Link) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	return owner, nil
}

// extraction is what is kept of graph.json while it is read. Its words are the strings that
// nodes and links share: IDs, paths and relations. Everything else names them by their number.
type extraction struct {
	words      []string
	nodes      []rawNode        // those in a code file, rationales aside
	rationales map[int32]string // a docstring by its node's ID
	links      []rawLink

	limits          extractionLimits
	text, linkCount int // what counts against them so far
}

// hold counts text that is kept.
func (e *extraction) hold(bytes int) error {
	if e.text += bytes; e.text > e.limits.text {
		return fmt.Errorf("%w: its names and docstrings take more than %d bytes", ErrTooLarge, e.limits.text)
	}
	return nil
}

func (e *extraction) countLink() error {
	if e.linkCount++; e.linkCount > e.limits.links {
		return fmt.Errorf("%w: more than %d links", ErrTooLarge, e.limits.links)
	}
	return nil
}

type rawNode struct {
	id, path        int32 // words
	label           string
	line, community int
}

type rawLink struct {
	source, target, relation int32 // words
	guess                    bool
}

// extractionLimits bound what is held of graph.json, which may have been made to be large. Past
// one of them it is ErrTooLarge.
type extractionLimits struct {
	nodes  int // in the file, kept or not
	links  int // in the file, kept or not, and those that addLinks makes of dispatches
	text   int // bytes of words, at wordCost more for each, of labels, docstrings and joined names
	value  int // bytes of the file that one value may take, since the decoder holds it whole, and more of a docstring's words
	stored int // bytes of the graph's text as Encode writes it, looked at before groups are made
}

// wordCost is about what a word costs beside its text.
const wordCost = 32

// graphifyLimits are for a worker of 1 GB. They have room for 25 times Weaver's own graph.
var graphifyLimits = extractionLimits{nodes: 400_000, links: 2_300_000, text: 40 << 20, value: 1 << 20, stored: maxStoredBytes}

// Longer IDs and relations are left out with their node or link: every answer repeats them. In
// bytes; the longest in real graphs have 120 and 14.
const (
	maxIDLen       = 500
	maxRelationLen = 50
)

// valueReader ends the reading of a value that takes more than limit bytes. The decoder asks for
// more only while the bytes it holds are the beginning of one value.
type valueReader struct {
	r     io.Reader
	dec   *json.Decoder
	limit int
	read  int64
}

func (v *valueReader) Read(p []byte) (int, error) {
	if v.read-v.dec.InputOffset() > int64(v.limit) {
		return 0, fmt.Errorf("%w: a value of more than %d bytes at byte %d", ErrTooLarge, v.limit, v.dec.InputOffset())
	}
	n, err := v.r.Read(p)
	v.read += int64(n)
	return n, err
}

// decodeExtraction reads graph.json one node and one link at a time.
func decodeExtraction(r io.Reader, files []string, limits extractionLimits) (*extraction, error) {
	limited := &valueReader{r: r, limit: limits.value}
	dec := json.NewDecoder(limited)
	limited.dec = dec
	out := &extraction{rationales: make(map[int32]string), limits: limits}
	isFile := make(map[string]bool, len(files))
	for _, f := range files {
		isFile[f] = true
	}
	numbers := make(map[string]int32)
	number := func(word string) (int32, error) {
		if i, ok := numbers[word]; ok {
			return i, nil
		}
		i := int32(len(out.words))
		numbers[word] = i
		out.words = append(out.words, word)
		return i, out.hold(len(word) + wordCost)
	}

	nodes := 0
	seen := make(map[int32]bool) // node IDs: the first node of an ID counts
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
		if nodes++; nodes > limits.nodes {
			return fmt.Errorf("%w: more than %d nodes", ErrTooLarge, limits.nodes)
		}
		if len(n.ID) > maxIDLen {
			return nil
		}
		id, err := number(n.ID)
		if err != nil || seen[id] {
			return err
		}
		seen[id] = true
		switch {
		case n.FileType == "rationale":
			docstring := cut(strings.Join(strings.Fields(n.Label), " "), maxCommentLen)
			out.rationales[id] = docstring
			return out.hold(len(docstring))
		case isFile[n.Path]:
			file, err := number(n.Path)
			if err != nil {
				return err
			}
			out.nodes = append(out.nodes, rawNode{
				id: id, label: n.Label, path: file,
				line: lineOf(n.Location), community: communityOf(n.Community),
			})
			return out.hold(len(n.Label))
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
		if err := out.countLink(); err != nil {
			return err
		}
		if len(l.Relation) > maxRelationLen {
			return nil
		}
		source, err1 := number(l.Source)
		target, err2 := number(l.Target)
		relation, err3 := number(l.Relation)
		out.links = append(out.links, rawLink{source, target, relation, l.Confidence == "INFERRED"})
		return cmp.Or(err1, err2, err3)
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
