package codegraph

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

// everything is a small graph that uses every field.
func everything() *Graph {
	return &Graph{
		Nodes: []Node{
			{ID: "a", Name: "a.ts", Path: "x/a.ts", Kind: KindFile},
			{ID: "b", Name: "b()", Path: "x/a.ts", Line: 3, Kind: KindFunction, Comment: "Does b.", Group: 1},
			{ID: "c", Name: "C", Path: "c.ts", Line: 1, Kind: KindDefinition, Group: 1},
		},
		Links:  []Link{{From: 0, To: 1, Relation: "contains"}, {From: 1, To: 2, Relation: "calls", Guess: true}},
		Groups: []Group{{ID: "a", Name: "a.ts", Place: "x"}, {ID: "b", Name: "b()", Place: "x/a.ts"}},
	}
}

// everythingStored is everything() as it is stored, unpacked.
const everythingStored = `{"paths":["x/a.ts","c.ts"],"relations":["contains","calls"],` +
	`"groups":[["a","a.ts","x"],["b","b()","x/a.ts"]],` +
	`"nodes":[["a","a.ts",0,0,0,"",0],["b","b()",0,3,1,"Does b.",1],["c","C",1,1,2,"",1]],` +
	`"links":[[0,1,0,false],[1,2,1,true]]}` + "\n"

// storedForms is the SHA-256 of everythingStored as each FormatVersion wrote it.
var storedForms = map[int]string{
	1: "6ccd392dd00129e9ef2ba5c5e1faaccae4df57c4eda5d66aa14ad5fa56a2c9ae",
}

func encoded(t *testing.T, g *Graph) []byte {
	t.Helper()
	data, err := g.Encode()
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	return data
}

func unpacked(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the stored form is not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("unpacking the stored form: %v", err)
	}
	return out
}

// packed is the gzip of the text, and of spaces after it up to size bytes in all.
func packed(t *testing.T, text string, size int) []byte {
	t.Helper()
	var out bytes.Buffer
	zw, err := gzip.NewWriterLevel(&out, gzip.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	spaces := bytes.Repeat([]byte(" "), 1<<20)
	_, err = io.WriteString(zw, text)
	for left := size - len(text); err == nil && left > 0; left -= len(spaces) {
		_, err = zw.Write(spaces[:min(left, len(spaces))])
	}
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestEncode_RoundTrip(t *testing.T) {
	for name, read := range map[string]func() *Graph{
		"the sample":            func() *Graph { return readSample(t, sampleJSON(t)) },
		"a graph with nothing":  func() *Graph { return readMade(t, nil, nil) },
		"a graph of each field": everything,
	} {
		t.Run(name, func(t *testing.T) {
			g := read()
			data := encoded(t, g)
			got, err := Decode(data)
			if err != nil {
				t.Fatalf("Decode() error = %v", err)
			}
			if !reflect.DeepEqual(got, g) {
				t.Errorf("Decode(Encode(g)) = %+v, want %+v", got, g)
			}
			// Of the graph read again, so that no order of a map shows.
			for range 5 {
				if !bytes.Equal(encoded(t, read()), data) {
					t.Fatal("two encodings differ")
				}
			}

			texts := map[string]*byte{}
			for _, n := range got.Nodes {
				if first, seen := texts[n.Path]; seen && first != unsafe.StringData(n.Path) {
					t.Errorf("%s has its own copy of %q", n.Name, n.Path)
				}
				texts[n.Path] = unsafe.StringData(n.Path)
			}
		})
	}
}

func TestFormatVersion_RisesWithTheStoredForm(t *testing.T) {
	got := fmt.Sprintf("%x", sha256.Sum256(unpacked(t, encoded(t, everything()))))
	if want := storedForms[FormatVersion]; got != want {
		t.Errorf("the stored form has SHA-256 %s, but version %d is listed with %q: raise FormatVersion and "+
			"add a line to storedForms, never change one", got, FormatVersion, want)
	}
}

func TestDecode_Refuses(t *testing.T) {
	// The base of the cases below is read, so that each is refused for what it changes.
	if got, err := Decode(packed(t, everythingStored, 0)); err != nil || !reflect.DeepEqual(got, everything()) {
		t.Fatalf("Decode(everythingStored) = %+v, %v", got, err)
	}
	with := func(old, new string) []byte {
		t.Helper()
		if !strings.Contains(everythingStored, old) {
			t.Fatalf("everythingStored holds no %s", old)
		}
		return packed(t, strings.Replace(everythingStored, old, new, 1), 0)
	}
	good := encoded(t, everything())

	refused := map[string][]byte{
		"nothing":                          nil,
		"random bytes":                     {0x8a, 0x02, 0x5c, 0xf1, 0x33, 0x90, 0x07, 0xde, 0x41, 0xbb, 0x6e, 0x19},
		"a gzip of other bytes":            packed(t, "\x00\x01graph", 0),
		"a cut text":                       packed(t, everythingStored[:len(everythingStored)/2], 0),
		"a text cut before its last brace": packed(t, strings.TrimSuffix(everythingStored, "}\n"), 0),
		"another shape":                    packed(t, `[]`, 0),
		"another member":                   packed(t, `{"surprise":[]}`, 0),
		"nodes that are no list":           with(`"nodes":[`, `"nodes":{},"other":[`),

		"no member at all":          packed(t, `{}`, 0),
		"a member missing":          with(`,"links":[[0,1,0,false],[1,2,1,true]]`, ``),
		"a member twice":            with(`"links":[`, `"links":[],"links":[`),
		"members out of order":      with(`"paths":["x/a.ts","c.ts"],"relations":["contains","calls"]`, `"relations":["contains","calls"],"paths":["x/a.ts","c.ts"]`),
		"a member after the last":   with("]}\n", `],"more":[]}`),
		"text after the last brace": with("]}\n", "]} x"),
		"a second graph":            packed(t, everythingStored+everythingStored, 0),

		"a node of no fields":         with(`["c","C",1,1,2,"",1]`, `[]`),
		"a node that is null":         with(`["c","C",1,1,2,"",1]`, `null`),
		"a node of one field":         with(`["c","C",1,1,2,"",1]`, `["c"]`),
		"a node of a field too few":   with(`["c","C",1,1,2,"",1]`, `["c","C",1,1,2,""]`),
		"a node of a field too many":  with(`["c","C",1,1,2,"",1]`, `["c","C",1,1,2,"",1,0]`),
		"a link of no fields":         with(`[1,2,1,true]`, `[]`),
		"a link of one field":         with(`[1,2,1,true]`, `[1]`),
		"a link of a field too many":  with(`[1,2,1,true]`, `[1,2,1,true,0]`),
		"a group of a field too few":  with(`["b","b()","x/a.ts"]`, `["b","b()"]`),
		"a group of a field too many": with(`["b","b()","x/a.ts"]`, `["b","b()","x/a.ts",""]`),
		"the first kind there is not": with(`1,1,2,"",1]`, `1,1,3,"",1]`),
		"a kind far from any":         with(`1,1,2,"",1]`, `1,1,200,"",1]`),

		"a node of nulls":          with(`["c","C",1,1,2,"",1]`, `[null,null,null,null,null,null,null]`),
		"a node with a null":       with(`["c","C",1,1,2,"",1]`, `["c",null,1,1,2,"",1]`),
		"a link of nulls":          with(`[1,2,1,true]`, `[null,null,null,null]`),
		"a group with a null":      with(`["b","b()","x/a.ts"]`, `["b","b()",null]`),
		"a path that is null":      with(`"c.ts"]`, `null]`),
		"a relation that is null":  with(`"calls"]`, `null]`),
		"a node that is no list":   with(`["c","C",1,1,2,"",1]`, `7`),
		"a line that is no number": with(`0,3,1,"Does b."`, `0,"3",1,"Does b."`),

		"a path past the table":      with(`["c","C",1,`, `["c","C",2,`),
		"a path below the table":     with(`["c","C",1,`, `["c","C",-1,`),
		"a group past the table":     with(`"Does b.",1]`, `"Does b.",2]`),
		"a group below the table":    with(`"Does b.",1]`, `"Does b.",-1]`),
		"a link from past the nodes": with(`[1,2,1,true]`, `[3,2,1,true]`),
		"a link to past the nodes":   with(`[1,2,1,true]`, `[1,3,1,true]`),
		"a link from below them":     with(`[1,2,1,true]`, `[-1,2,1,true]`),
		"a link to below them":       with(`[1,2,1,true]`, `[1,-1,1,true]`),
		"a relation past the table":  with(`[1,2,1,true]`, `[1,2,2,true]`),
		"a relation below it":        with(`[1,2,1,true]`, `[1,2,-1,true]`),
	}
	// Cut in the header, in the body, and in the sum at the end, which leaves all of the text.
	for _, end := range []int{5, len(good) / 2, len(good) - 9, len(good) - 1} {
		refused[fmt.Sprintf("a body cut after %d of %d bytes", end, len(good))] = good[:end]
	}
	for name, data := range refused {
		if g, err := Decode(data); err == nil || g != nil {
			t.Errorf("%s: Decode() = %+v, %v; want an error", name, g, err)
		}
	}
}

func TestDecode_WhiteSpaceAfter(t *testing.T) {
	got, err := Decode(packed(t, everythingStored+" \t\r\n", len(everythingStored)+10_000))
	if err != nil || !reflect.DeepEqual(got, everything()) {
		t.Errorf("Decode() = %+v, %v", got, err)
	}
}

// refusedAsTooLarge checks that an error says so, and that nothing came with it.
func refusedAsTooLarge(t *testing.T, got any, err error) {
	t.Helper()
	if !errors.Is(err, ErrTooLarge) || !reflect.ValueOf(got).IsNil() {
		t.Errorf("something came with it: %v, error %v; want ErrTooLarge and nothing else", !reflect.ValueOf(got).IsNil(), err)
	}
}

// It must never be more, or a graph that can be stored would be refused; nor much less, or it
// would refuse nothing.
func TestLeastStored(t *testing.T) {
	for name, g := range map[string]*Graph{"everything": everything(), "the sample": readSample(t, sampleJSON(t)), "nothing": {}} {
		stored := len(unpacked(t, encoded(t, g)))
		if least := g.leastStored(); least > stored || least < stored/2 && len(g.Nodes) > 3 {
			t.Errorf("%s: leastStored() = %d of %d bytes", name, least, stored)
		}
	}
}

func TestEncode_Limit(t *testing.T) {
	g := readSample(t, sampleJSON(t))
	data := encoded(t, g)
	size := len(unpacked(t, data))

	at, err := g.encode(size)
	if err != nil || !bytes.Equal(at, data) {
		t.Errorf("at the limit: %d bytes, %v; want what Encode gives", len(at), err)
	}
	if got, err := decode(at, size); err != nil || !reflect.DeepEqual(got, g) {
		t.Errorf("what is accepted at a limit is not read at it: %v", err)
	}
	for _, limit := range []int{size - 1, size / 2, 0} {
		got, err := g.encode(limit)
		refusedAsTooLarge(t, got, err)
	}
}

// The text is written a record at a time, so that a graph far past the limit is given up at the
// limit rather than held whole first.
func TestEncode_StopsAtTheLimit(t *testing.T) {
	g := &Graph{Nodes: make([]Node, 40_000), Groups: []Group{{}}}
	comment := strings.Repeat("<", 400) // six bytes of text each
	for i := range g.Nodes {
		g.Nodes[i] = Node{ID: "n", Name: "n", Path: "a.ts", Comment: comment}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := g.encode(1 << 20)
	runtime.ReadMemStats(&after)
	refusedAsTooLarge(t, got, err)
	if bytes := after.TotalAlloc - before.TotalAlloc; bytes > 16<<20 {
		t.Errorf("allocated %d MB for a text given up at 1, want at most 16", bytes>>20)
	}
}

func TestDecode_Limit(t *testing.T) {
	size := len(everythingStored)
	data := packed(t, everythingStored, 0)
	if got, err := decode(data, size); err != nil || !reflect.DeepEqual(got, everything()) {
		t.Errorf("at the limit: %+v, %v", got, err)
	}
	// A byte over is found after the last brace, half the text inside a list of records.
	for _, limit := range []int{size - 1, size / 2, 0} {
		got, err := decode(data, limit)
		refusedAsTooLarge(t, got, err)
	}
	// Far over, in the white space after the graph.
	got, err := decode(packed(t, everythingStored, size+100_000), size+10)
	refusedAsTooLarge(t, got, err)
}

// The API weighs a stored graph before it decodes it.
func TestStoredText(t *testing.T) {
	for name, g := range map[string]*Graph{"the sample": readSample(t, sampleJSON(t)), "an empty graph": {}} {
		data, err := g.Encode()
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		if got := StoredText(data); got != len(text) {
			t.Errorf("%s: StoredText() = %d, want %d", name, got, len(text))
		}
	}
	// Data too short to be gzip says nothing.
	for _, data := range [][]byte{nil, {}, {1, 2, 3}, []byte("not gzip"), bytes.Repeat([]byte{1}, 17)} {
		if got := StoredText(data); got != 0 {
			t.Errorf("StoredText(%q) = %d, want 0", data, got)
		}
	}
}
