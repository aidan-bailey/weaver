package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestMemoryType_Variants(t *testing.T) {
	for _, c := range []struct{ name, content, want string }{
		{"metadata type", "---\nname: n\nmetadata:\n  type: feedback\n---\nbody", "feedback"},
		{"top-level type, mixed case", "---\ntype: User\n---\n", "user"},
		{"quoted", "---\nmetadata:\n  type: 'project'\n---\n", "project"},
		{"double quoted", "---\nmetadata:\n  type: \"Reference\"\n---\n", "reference"},
		{"metadata wins over top-level", "---\ntype: user\nmetadata:\n  type: feedback\n---\n", "feedback"},
		{"top-level after metadata block", "---\nmetadata:\n  node_type: memory\ntype: project\n---\n", "project"},
		{"CRLF and BOM", "\uFEFF---\r\nmetadata:\r\n  type: feedback\r\n---\r\n", "feedback"},
		{"no frontmatter", "type: feedback\nbody", ""},
		{"unclosed block", "---\ntype: feedback\nno closing", ""},
		{"unknown type", "---\ntype: gadget\n---\n", "gadget"},
		{"type in the body", "---\nname: n\n---\ntype: feedback\n", ""},
		{"indented type outside metadata", "---\nother:\n  type: feedback\n---\n", ""},
		{"empty", "", ""},
	} {
		if got := memoryType(c.content); got != c.want {
			t.Errorf("%s: memoryType = %q, want %q", c.name, got, c.want)
		}
	}
}

// rankFile is a live memory file of a type, created at a day offset.
func rankFile(path, typ string, day int) model.MemoryVersion {
	f := memFile(path, "---\nname: "+strings.TrimSuffix(path, ".md")+"\nmetadata:\n  type: "+typ+"\n---\n")
	f.CreatedAt = time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)
	return f
}

// flagFact gives the file one valid fact and, when invalid, a second that a
// live version of another file invalidated: the file is flagged, not all invalid.
// With onlyInvalid the file holds just the invalid fact, so every fact is invalid.
func flagFact(x *factFixture, path string, invalid, onlyInvalid bool) {
	_, v := x.file(path, 1)
	if !onlyInvalid {
		x.fact("valid fact of "+path, uuid.New(), uuid.New(), nil, v)
	}
	if invalid {
		o, _ := x.file("other-"+path, 1)
		inv := x.version(o, 1, true)
		x.fact("invalid fact of "+path, uuid.New(), uuid.New(), &inv, v)
	}
}

func indexPaths(idx string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimSuffix(idx, "\n"), "\n") {
		if l == "" {
			continue
		}
		out = append(out, l[strings.Index(l, "(")+1:strings.Index(l, ")")])
	}
	return out
}

func samePaths(got, want []string) bool { return strings.Join(got, ",") == strings.Join(want, ",") }

func TestRankedIndex_TypeOrder(t *testing.T) {
	files := []model.MemoryVersion{
		rankFile("a-other.md", "gadget", 1), rankFile("b-ref.md", "reference", 1), rankFile("c-proj.md", "project", 1),
		rankFile("d-user.md", "user", 1), rankFile("e-fb.md", "feedback", 1),
		memFile("f-none.md", "no frontmatter"),
	}
	idx, trunc := buildRankedMemoryIndex(files, computeFactView(newFactFixture().g))
	want := []string{"e-fb.md", "d-user.md", "c-proj.md", "b-ref.md", "a-other.md", "f-none.md"}
	if got := indexPaths(idx); !samePaths(got, want) || trunc {
		t.Errorf("order = %v (truncated %v), want %v", got, trunc, want)
	}
}

func TestRankedIndex_FlaggedSinkWithinType(t *testing.T) {
	x := newFactFixture()
	flagFact(x, "fb-flagged.md", true, false)
	flagFact(x, "fb-clean.md", false, false)
	flagFact(x, "user-clean.md", false, false)
	files := []model.MemoryVersion{
		rankFile("user-clean.md", "user", 9),
		rankFile("fb-flagged.md", "feedback", 9),
		rankFile("fb-clean.md", "feedback", 1),
	}
	idx, _ := buildRankedMemoryIndex(files, computeFactView(x.g))
	// A flagged feedback file sinks below the unflagged feedback one, but stays above user.
	want := []string{"fb-clean.md", "fb-flagged.md", "user-clean.md"}
	if got := indexPaths(idx); !samePaths(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestRankedIndex_RecencyThenPathTiebreak(t *testing.T) {
	files := []model.MemoryVersion{
		rankFile("old.md", "project", 1), rankFile("z-same.md", "project", 5),
		rankFile("a-same.md", "project", 5), rankFile("new.md", "project", 9),
	}
	idx, _ := buildRankedMemoryIndex(files, computeFactView(newFactFixture().g))
	want := []string{"new.md", "a-same.md", "z-same.md", "old.md"}
	if got := indexPaths(idx); !samePaths(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestRankedIndex_LeavesOutAllInvalid(t *testing.T) {
	x := newFactFixture()
	flagFact(x, "dead.md", true, true)
	flagFact(x, "fine.md", false, false)
	files := []model.MemoryVersion{
		rankFile("dead.md", "feedback", 1), rankFile("fine.md", "feedback", 1),
		rankFile("nofacts.md", "feedback", 1), // not in the graph at all
	}
	idx, _ := buildRankedMemoryIndex(files, computeFactView(x.g))
	want := []string{"fine.md", "nofacts.md"}
	if got := indexPaths(idx); !samePaths(got, want) {
		t.Errorf("paths = %v, want %v (dead.md left out, a file with no facts kept)", got, want)
	}
}

func TestRankedIndex_Caps(t *testing.T) {
	view := computeFactView(newFactFixture().g)
	var files []model.MemoryVersion
	for i := 0; i < 201; i++ {
		files = append(files, memFile(fmt.Sprintf("f%03d.md", i), ""))
	}
	idx, trunc := buildRankedMemoryIndex(files, view)
	if n := strings.Count(idx, "\n"); n != 200 || !trunc {
		t.Errorf("lines = %d, truncated = %v; want 200, true", n, trunc)
	}

	files = nil
	desc := strings.Repeat("d", 300)
	for i := 0; i < 100; i++ {
		files = append(files, memFile(fmt.Sprintf("f%03d.md", i), "---\ndescription: "+desc+"\n---\n"))
	}
	idx, trunc = buildRankedMemoryIndex(files, view)
	if len(idx) > 25000 || !trunc || !strings.HasSuffix(idx, "\n") {
		t.Errorf("bytes = %d, truncated = %v, whole lines = %v", len(idx), trunc, strings.HasSuffix(idx, "\n"))
	}
}

func TestRankedIndex_LineMatchesFrontmatterIndex(t *testing.T) {
	files := []model.MemoryVersion{memFile("b.md", "---\nname: Bee\ndescription: \"the b one\"\n---\nbody"), memFile("a.md", "plain")}
	ranked, _ := buildRankedMemoryIndex(files, computeFactView(newFactFixture().g))
	plain, _ := buildMemoryIndex(files)
	// Same two lines, in the ranked order (both untyped and equally old: by path).
	if ranked != plain {
		t.Errorf("ranked = %q, plain = %q", ranked, plain)
	}
}

func TestMemoryService_ListRankedOnlyWhenCaughtUp(t *testing.T) {
	ctx := context.Background()
	x := newFactFixture()
	x.file("a.md", 1)
	x.file("b.md", 1)
	files := []model.MemoryVersion{rankFile("a.md", "project", 1), rankFile("b.md", "feedback", 1)}

	for _, c := range []struct {
		name       string
		caughtUp   bool
		wantSource string
		wantOrder  []string
	}{
		{"caught up", true, "ranked", []string{"b.md", "a.md"}},
		{"still catching up", false, "frontmatter", []string{"a.md", "b.md"}},
	} {
		e := newFactsEnv(&memFacts{graph: x.g, status: &model.MemoryGraphRepoStatus{CaughtUp: c.caughtUp}}, &memGraphStatus{up: true})
		e.store.current = files
		set, err := e.svc.List(ctx, e.info, e.repoID, false)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if set.IndexSource != c.wantSource || !samePaths(indexPaths(set.Index), c.wantOrder) {
			t.Errorf("%s: source %q, order %v; want %q, %v", c.name, set.IndexSource, indexPaths(set.Index), c.wantSource, c.wantOrder)
		}
	}

	// Graphiti off: the frontmatter order.
	e := newFactsEnv(nil, nil)
	e.store.current = files
	set, err := e.svc.List(ctx, e.info, e.repoID, false)
	if err != nil || set.IndexSource != "frontmatter" || !samePaths(indexPaths(set.Index), []string{"a.md", "b.md"}) {
		t.Errorf("disabled: %+v, %v", set, err)
	}
}
