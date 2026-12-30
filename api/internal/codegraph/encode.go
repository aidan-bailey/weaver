package codegraph

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// What a stored graph may unpack to.
const maxDecodedBytes = 256 << 20

// stored is a graph as it is stored: gzip over this as JSON. A node is
// [id, name, path, line, kind, comment, group], a link [from, to, relation, guess] and a group
// [id, name, place], where path, relation, group, from and to are indexes. What an index points
// into stands before it, so that Decode checks each as it reads it.
type stored struct {
	Paths     []string `json:"paths"`
	Relations []string `json:"relations"`
	Groups    [][]any  `json:"groups"`
	Nodes     [][]any  `json:"nodes"`
	Links     [][]any  `json:"links"`
}

// The fields of a stored node, link and group, in their order. Encode writes what these point
// at, and Decode reads into it.
func nodeFields(n *Node, path *int) []any {
	return []any{&n.ID, &n.Name, path, &n.Line, &n.Kind, &n.Comment, &n.Group}
}

func linkFields(l *Link, relation *int) []any { return []any{&l.From, &l.To, relation, &l.Guess} }

func groupFields(gr *Group) []any { return []any{&gr.ID, &gr.Name, &gr.Place} }

// table numbers strings in the order they first appear.
type table struct {
	words []string
	at    map[string]int
}

func newTable() *table { return &table{words: []string{}, at: map[string]int{}} }

// index is the word's number, as a field of a stored node or link.
func (t *table) index(word string) *int {
	i, ok := t.at[word]
	if !ok {
		i = len(t.words)
		t.words, t.at[word] = append(t.words, word), i
	}
	return &i
}

// Encode gives the form in which a graph is stored. The same graph gives the same bytes.
func (g *Graph) Encode() ([]byte, error) {
	paths, relations := newTable(), newTable()
	form := stored{
		Groups: make([][]any, len(g.Groups)),
		Nodes:  make([][]any, len(g.Nodes)),
		Links:  make([][]any, len(g.Links)),
	}
	for i := range g.Groups {
		form.Groups[i] = groupFields(&g.Groups[i])
	}
	for i := range g.Nodes {
		form.Nodes[i] = nodeFields(&g.Nodes[i], paths.index(g.Nodes[i].Path))
	}
	for i := range g.Links {
		form.Links[i] = linkFields(&g.Links[i], relations.index(g.Links[i].Relation))
	}
	form.Paths, form.Relations = paths.words, relations.words

	var out bytes.Buffer
	zw := gzip.NewWriter(&out) // its header holds no time and no name
	if err := json.NewEncoder(zw).Encode(form); err != nil {
		return nil, fmt.Errorf("encoding a graph: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("compressing a graph: %w", err)
	}
	return out.Bytes(), nil
}

// Decode reads what Encode gave. Nodes of one file share the text of its path.
func Decode(data []byte) (*Graph, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decoding a graph: %w", err)
	}
	limited := &io.LimitedReader{R: zr, N: maxDecodedBytes + 1}
	g, err := decodeStored(json.NewDecoder(limited))
	if err == nil {
		// To the end, where gzip checks its sum.
		_, err = io.Copy(io.Discard, limited)
	}
	switch {
	case limited.N == 0:
		err = fmt.Errorf("it unpacks to more than %d MB", maxDecodedBytes>>20)
	case errors.Is(err, io.EOF):
		err = io.ErrUnexpectedEOF // the text is cut
	}
	if err != nil {
		return nil, fmt.Errorf("decoding a graph: %w", err)
	}
	return g, nil
}

// decodeStored reads one node, link and group at a time, so that the unpacked text is never held
// as a whole.
func decodeStored(dec *json.Decoder) (*Graph, error) {
	g := &Graph{Nodes: []Node{}} // as FromGraphify gives a graph without nodes
	var paths, relations []string

	words := func(into *[]string) func() error {
		return func() error {
			var word string
			err := dec.Decode(&word)
			*into = append(*into, word)
			return err
		}
	}
	group := func() error {
		var gr Group
		fields := groupFields(&gr)
		err := dec.Decode(&fields)
		g.Groups = append(g.Groups, gr)
		return err
	}
	node := func() error {
		var n Node
		var path int
		fields := nodeFields(&n, &path)
		if err := dec.Decode(&fields); err != nil {
			return err
		}
		if !within(path, len(paths)) || !within(n.Group, len(g.Groups)) {
			return fmt.Errorf("node %d has path %d of %d and group %d of %d",
				len(g.Nodes), path, len(paths), n.Group, len(g.Groups))
		}
		n.Path = paths[path]
		g.Nodes = append(g.Nodes, n)
		return nil
	}
	link := func() error {
		var l Link
		var relation int
		fields := linkFields(&l, &relation)
		if err := dec.Decode(&fields); err != nil {
			return err
		}
		if !within(l.From, len(g.Nodes)) || !within(l.To, len(g.Nodes)) || !within(relation, len(relations)) {
			return fmt.Errorf("link %d joins %d and %d of %d nodes by relation %d of %d",
				len(g.Links), l.From, l.To, len(g.Nodes), relation, len(relations))
		}
		l.Relation = relations[relation]
		g.Links = append(g.Links, l)
		return nil
	}

	err := members(dec, '{', func() error {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		var one func() error
		switch key {
		case "paths":
			one = words(&paths)
		case "relations":
			one = words(&relations)
		case "groups":
			one = group
		case "nodes":
			one = node
		case "links":
			one = link
		default:
			return fmt.Errorf("unknown member %v", key)
		}
		return members(dec, '[', one)
	})
	if err != nil {
		return nil, err
	}
	return g, nil
}

// within reports whether i is an index of a table of n.
func within(i, n int) bool { return i >= 0 && i < n }
