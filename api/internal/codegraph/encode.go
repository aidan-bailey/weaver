package codegraph

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// ErrTooLarge says that a graph is too large to store: its text would be, or is, past the limit.
var ErrTooLarge = errors.New("code graph too large")

// What a stored graph may unpack to. The API runs in 512 MB and keeps four graphs decoded, each
// with its index: Weaver's 3.6 MB of text takes about 12 MB there, so 64 MB would take over 200 MB.
const maxStoredBytes = 32 << 20

// A graph is stored as gzip over one JSON object with these members, in this order:
//
//	paths     [path, ...]
//	relations [relation, ...]
//	groups    [[id, name, place], ...]
//	nodes     [[id, name, path, line, kind, comment, group], ...]
//	links     [[from, to, relation, guess], ...]
//
// In a record path, relation, group, from and to are indexes. What an index points into stands
// before it, so that Decode checks each as it reads it. Encode writes and Decode reads one record
// at a time, so that neither holds the whole text.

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

// textWriter writes the text of a stored graph, up to a limit. It keeps the first error, and
// writes nothing after it.
type textWriter struct {
	w           io.Writer
	limit, size int
	err         error
}

func (t *textWriter) text(text []byte) {
	if t.err == nil && len(text) > t.limit-t.size {
		t.err = fmt.Errorf("%w: it would unpack to more than %d bytes", ErrTooLarge, t.limit)
	}
	if t.err != nil {
		return
	}
	t.size += len(text)
	_, t.err = t.w.Write(text)
}

// list writes the text before a list, and its n records.
func (t *textWriter) list(before string, n int, record func(i int) any) {
	t.text([]byte(before))
	for i := 0; i < n && t.err == nil; i++ {
		data, err := json.Marshal(record(i))
		if err != nil {
			t.err = err
			return
		}
		if i > 0 {
			t.text([]byte(","))
		}
		t.text(data)
	}
}

// leastStored is what the graph's text takes at the least when it is stored: known before its
// groups are, and without writing it.
func (g *Graph) leastStored() int {
	digits := func(n int) int {
		count := 1
		for ; n > 9; n /= 10 {
			count++
		}
		return count
	}
	const node, link = 18, 11 // a record without its texts, or without the numbers of its ends
	size := 0
	for i := range g.Nodes {
		n := &g.Nodes[i]
		size += node + len(n.ID) + len(n.Name) + len(n.Comment)
	}
	for i := range g.Links {
		size += link + digits(g.Links[i].From) + digits(g.Links[i].To)
	}
	return size
}

// Encode gives the form in which a graph is stored. The same graph gives the same bytes. A graph
// that would unpack to more than Decode reads gives ErrTooLarge.
func (g *Graph) Encode() ([]byte, error) { return g.encode(maxStoredBytes) }

// encode is Encode with the limit of the unpacked text.
func (g *Graph) encode(limit int) ([]byte, error) {
	// The tables are written first, so they are filled first.
	paths, relations := newTable(), newTable()
	for i := range g.Nodes {
		paths.index(g.Nodes[i].Path)
	}
	for i := range g.Links {
		relations.index(g.Links[i].Relation)
	}

	var out bytes.Buffer
	zw := gzip.NewWriter(&out) // its header holds no time and no name
	t := &textWriter{w: zw, limit: limit}
	t.list(`{"paths":[`, len(paths.words), func(i int) any { return paths.words[i] })
	t.list(`],"relations":[`, len(relations.words), func(i int) any { return relations.words[i] })
	t.list(`],"groups":[`, len(g.Groups), func(i int) any { return groupFields(&g.Groups[i]) })
	t.list(`],"nodes":[`, len(g.Nodes), func(i int) any {
		return nodeFields(&g.Nodes[i], paths.index(g.Nodes[i].Path))
	})
	t.list(`],"links":[`, len(g.Links), func(i int) any {
		return linkFields(&g.Links[i], relations.index(g.Links[i].Relation))
	})
	t.text([]byte("]}\n"))
	if t.err == nil {
		t.err = zw.Close()
	}
	if t.err != nil {
		return nil, fmt.Errorf("encoding a graph: %w", t.err)
	}
	return out.Bytes(), nil
}

// The least a gzip stream takes: its header of 10 bytes and its trailer of 8.
const minGzipBytes = 18

// StoredText is how many bytes a stored graph unpacks to, as gzip's last four bytes say, or 0 for
// data too short to say. Nothing checks it before Decode does: it is for judging how much memory a
// graph will take before it is decoded.
func StoredText(data []byte) int {
	if len(data) < minGzipBytes {
		return 0
	}
	return int(binary.LittleEndian.Uint32(data[len(data)-4:]))
}

// Decode reads what Encode gave, and nothing else. Nodes of one file share the text of its path.
func Decode(data []byte) (*Graph, error) { return decode(data, maxStoredBytes) }

// decode is Decode with the limit of the unpacked text.
func decode(data []byte, limit int) (*Graph, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decoding a graph: %w", err)
	}
	limited := &io.LimitedReader{R: zr, N: int64(limit) + 1}
	dec := json.NewDecoder(limited)
	g, err := decodeStored(dec)
	if err == nil {
		// To the end, where gzip checks its sum.
		err = onlySpace(io.MultiReader(dec.Buffered(), limited))
	}
	switch {
	case limited.N == 0:
		err = fmt.Errorf("%w: it unpacks to more than %d bytes", ErrTooLarge, limit)
	case errors.Is(err, io.EOF):
		err = io.ErrUnexpectedEOF // the text is cut
	}
	if err != nil {
		return nil, fmt.Errorf("decoding a graph: %w", err)
	}
	return g, nil
}

// onlySpace reads to the end, and fails on anything but JSON's white space.
func onlySpace(r io.Reader) error {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if len(bytes.TrimLeft(buf[:n], " \t\r\n")) > 0 {
			return errors.New("there is more after the graph")
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// decodeStored reads the object that Encode writes, up to its closing brace.
func decodeStored(dec *json.Decoder) (*Graph, error) {
	g := &Graph{Nodes: []Node{}} // as FromGraphify gives a graph without nodes
	var paths, relations []string

	words := func(into *[]string) func() error {
		return func() error {
			var word *string
			if err := dec.Decode(&word); err != nil {
				return err
			}
			if word == nil {
				return errors.New("a path or a relation is null")
			}
			*into = append(*into, *word)
			return nil
		}
	}
	// record reads one record into the fields, which it must have as many of, none of them null:
	// a null leaves nil where the pointer to its field was.
	record := func(fields []any) error {
		want := len(fields)
		if err := dec.Decode(&fields); err != nil {
			return err
		}
		if len(fields) != want || slices.Contains(fields, nil) {
			return fmt.Errorf("a record of %d fields, want %d and none of them null", len(fields), want)
		}
		return nil
	}
	group := func() error {
		var gr Group
		err := record(groupFields(&gr))
		g.Groups = append(g.Groups, gr)
		return err
	}
	node := func() error {
		var n Node
		var path int
		if err := record(nodeFields(&n, &path)); err != nil {
			return err
		}
		if n.Kind > KindDefinition {
			return fmt.Errorf("node %d is of kind %d, which there is not", len(g.Nodes), n.Kind)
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
		if err := record(linkFields(&l, &relation)); err != nil {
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

	expect := func(want json.Token) error {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if t != want {
			return fmt.Errorf("got %v at byte %d, want %v", t, dec.InputOffset(), want)
		}
		return nil
	}
	if err := expect(json.Delim('{')); err != nil {
		return nil, err
	}
	for _, member := range []struct {
		name string
		one  func() error
	}{
		{"paths", words(&paths)}, {"relations", words(&relations)}, {"groups", group}, {"nodes", node}, {"links", link},
	} {
		if err := expect(member.name); err != nil {
			return nil, err
		}
		if err := members(dec, '[', member.one); err != nil {
			return nil, err
		}
	}
	if err := expect(json.Delim('}')); err != nil {
		return nil, err
	}
	return g, nil
}

// within reports whether i is an index of a table of n.
func within(i, n int) bool { return i >= 0 && i < n }
